"use client"

import { useCallback, useMemo, useRef, useState, type KeyboardEvent } from "react"
import { Pause, Play, RefreshCw } from "lucide-react"
import { GammaButton } from "./gamma/button"
import { Facts, LineState, PageBody, Section } from "./page/page"
import { Columns, PlainTable, StateMark } from "./page/parts"
import {
  buildServiceInvestigationModel,
  formatErrorRatioPct,
  formatInvestigationTime,
  formatInvestigationTimeLabel,
  formatLatencyMs,
  formatThroughputCompact,
  formatThroughputExact,
  type InvestigationReading,
  type ServiceInvestigationInput,
  type ServiceInvestigationModel,
  type ServiceInvestigationTrace,
  type TraceResultCoverage,
} from "./service-investigation-data"
import { BenchHead, Note, type BenchFrame } from "./workbenches/bench"
import { ServiceTracks } from "./workbenches/service-tracks"
import "./lazy-style-boundary.css?service-investigation-view"
import styles from "./service-investigation-view.module.css"

export interface ServiceInvestigationViewProps {
  input: ServiceInvestigationInput
  theme?: "light" | "dark"
  /** Controlled pause (optional; otherwise the view keeps its own for the session). */
  paused?: boolean
  frozenAtMs?: number | null
  onTogglePause?: (nextPaused: boolean) => void
  onRefresh?: () => void
  onSelectTrace?: (
    trace: ServiceInvestigationTrace,
    scope: { service: string; environment: string; rangeStartMs: number; rangeEndMs: number },
  ) => void
  defaultShowExactData?: boolean
  frame?: BenchFrame
}

function sentence(model: ServiceInvestigationModel, selected: InvestigationReading | null): string {
  const now = model.latest?.p95Ms ?? null
  if (selected && !selected.available) return `No reading came from ${model.service} at that minute.`
  if (selected && selected.p95Ms !== null) {
    const then = `The slowest 5% of requests to ${model.service} took ${formatLatencyMs(selected.p95Ms)}`
    return now === null || selected === model.latest ? `${then}.` : `${then}. They take ${formatLatencyMs(now)} now.`
  }
  return now === null ? `No reading from ${model.service} in this time.` : `The slowest 5% of requests to ${model.service} take ${formatLatencyMs(now)}.`
}

function missingWords(model: ServiceInvestigationModel): string | null {
  const { missingCount, missingIntervals } = model.metricCoverage
  if (missingCount === 0) return null
  const spans = missingIntervals.map((gap) => {
    const from = formatInvestigationTime(gap.startMs, model.timeZone)
    const to = formatInvestigationTime(gap.endMs, model.timeZone)
    return from === to ? from : `${from} to ${to}`
  })
  return `${missingCount} ${missingCount === 1 ? "reading" : "readings"} did not come: ${spans.join(", ")}. The lines stop there.`
}

function requestsWords(coverage: TraceResultCoverage): string {
  if (coverage.status === "error") return coverage.errorMessage ? `Asking failed: ${coverage.errorMessage}` : "Asking failed"
  const came = `${coverage.returnedCount} came back`
  if (!coverage.totalKnown) return `${came}. There may be more.`
  return coverage.totalCount === undefined ? came : `${came} of ${coverage.totalCount}`
}

function ExactData({ model, selected, onSelect }: { model: ServiceInvestigationModel; selected: InvestigationReading | null; onSelect: (at: number) => void }) {
  return (
    <Section title="Every reading" meta={`${model.metricCoverage.observedCount} of ${model.metricCoverage.expectedCount} came`} data-testid="exact-data-panel">
      <div className={styles.exact}>
        <PlainTable label={`Every reading of ${model.service}`}>
          <thead>
            <tr>
              <th scope="col">Time, {model.timeZone}</th>
              <th scope="col" data-num>
                Half took
              </th>
              <th scope="col" data-num>
                Slowest 5%
              </th>
              <th scope="col" data-num>
                Slowest 1%
              </th>
              <th scope="col" data-num>
                Requests
              </th>
              <th scope="col" data-num>
                Failing
              </th>
              <th scope="col">Reading</th>
            </tr>
          </thead>
          <tbody>
            {model.grid.map((row) => (
              <tr key={row.timestampMs} data-chosen={row === selected}>
                <td>
                  <button type="button" onClick={() => onSelect(row.timestampMs)}>
                    {formatInvestigationTime(row.timestampMs, model.timeZone)}
                  </button>
                </td>
                <td data-num>{formatLatencyMs(row.p50Ms)}</td>
                <td data-num>{formatLatencyMs(row.p95Ms)}</td>
                <td data-num>{formatLatencyMs(row.p99Ms)}</td>
                <td data-num>{formatThroughputExact(row.requestsPerSec)}</td>
                <td data-num>{formatErrorRatioPct(row.errorRatioPct)}</td>
                <td>{row.available ? "Came" : "Missing"}</td>
              </tr>
            ))}
          </tbody>
        </PlainTable>
      </div>
    </Section>
  )
}

function Traces({ model, onSelectTrace }: { model: ServiceInvestigationModel; onSelectTrace: ServiceInvestigationViewProps["onSelectTrace"] }) {
  const scope = { service: model.service, environment: model.environment, rangeStartMs: model.rangeStartMs, rangeEndMs: model.rangeEndMs }
  return (
    <Section title="Requests from this time" meta={<span data-testid="trace-coverage-label">{requestsWords(model.traceCoverage)}</span>} data-region="matching-traces">
      {model.traces.length === 0 ? (
        <Note>No request came back for this time.</Note>
      ) : (
        <PlainTable label="Requests from this time">
          <thead>
            <tr>
              <th scope="col">Started, {model.timeZone}</th>
              <th scope="col">Trace</th>
              <th scope="col">Request</th>
              <th scope="col">Recorded</th>
              <th scope="col" data-num>
                Took
              </th>
            </tr>
          </thead>
          <tbody>
            {model.traces.map((trace) => (
              <tr key={trace.traceId}>
                <td>{formatInvestigationTime(trace.startTimestampMs, model.timeZone, true)}</td>
                <td>
                  {onSelectTrace ? (
                    <button type="button" className={styles.trace} onClick={() => onSelectTrace(trace, scope)}>
                      {trace.traceId}
                    </button>
                  ) : (
                    <code>{trace.traceId}</code>
                  )}
                </td>
                <td>
                  <code>{trace.operation}</code>
                </td>
                <td>{trace.spanCoverage === "complete" ? "Whole" : "In part"}</td>
                <td data-num>{formatLatencyMs(trace.durationMs)}</td>
              </tr>
            ))}
          </tbody>
        </PlainTable>
      )}
    </Section>
  )
}

/** One service over one stretch of time: how slow, how busy and how much failed at the minute in question. */
export function ServiceInvestigationView({
  input,
  theme = "light",
  paused: controlledPaused,
  frozenAtMs: controlledFrozenAtMs,
  onTogglePause,
  onRefresh,
  onSelectTrace,
  defaultShowExactData = false,
  frame,
}: ServiceInvestigationViewProps) {
  const model = useMemo(() => buildServiceInvestigationModel(input), [input])
  const plot = useRef<SVGSVGElement | null>(null)
  const [localPaused, setLocalPaused] = useState(false)
  const [localFrozenAtMs, setLocalFrozenAtMs] = useState<number | null>(null)
  const [heldMs, setHeldMs] = useState<number | null>(input.initialSelectedTimestampMs ?? null)
  const [hoveredMs, setHoveredMs] = useState<number | null>(null)
  const [showExact, setShowExact] = useState(defaultShowExactData)

  const latestMs = model.latest?.timestampMs ?? model.rangeEndMs
  const paused = controlledPaused ?? localPaused
  const frozenAtMs = controlledFrozenAtMs ?? (paused ? (localFrozenAtMs ?? latestMs) : null)
  // A minute that a refresh moved out of range no longer has figures to show.
  const outOfRange = heldMs !== null && (heldMs < model.rangeStartMs || heldMs > model.rangeEndMs)
  const selectedMs = outOfRange ? null : heldMs
  const index = selectedMs === null ? -1 : model.grid.findIndex((row) => row.timestampMs === selectedMs)
  const selected = index >= 0 ? model.grid[index]! : null
  const hovered = hoveredMs === null ? null : (model.grid.find((row) => row.timestampMs === hoveredMs) ?? null)
  const time = (at: number) => formatInvestigationTime(at, model.timeZone)
  const between = `${time(model.rangeStartMs)} to ${formatInvestigationTimeLabel(model.rangeEndMs, model.timeZone)}`

  const togglePause = () => {
    if (onTogglePause) return onTogglePause(!paused)
    setLocalPaused(!paused)
    setLocalFrozenAtMs(paused ? null : latestMs)
  }

  const step = useCallback(
    (by: number) => {
      if (model.grid.length === 0) return
      const from = index >= 0 ? index : model.grid.length - 1
      setHeldMs(model.grid[Math.max(0, Math.min(model.grid.length - 1, from + by))]!.timestampMs)
    },
    [model.grid, index],
  )

  const clear = () => {
    setHeldMs(null)
    setHoveredMs(null)
    plot.current?.focus()
  }

  const onPlotKey = (event: KeyboardEvent<SVGSVGElement>) => {
    const acts: Partial<Record<string, () => void>> = {
      ArrowLeft: () => step(-1),
      ArrowRight: () => step(1),
      Home: () => step(-model.grid.length),
      End: () => step(model.grid.length),
      Enter: () => setHeldMs(selectedMs ?? latestMs),
      Escape: clear,
    }
    const act = acts[event.key]
    if (!act) return
    event.preventDefault()
    act()
  }

  const nothing = model.metricCoverage.observedCount === 0
  const empty = nothing && model.traces.length === 0
  const missing = missingWords(model)

  return (
    <section data-gamma-theme={theme} data-status={model.status} aria-label={`${model.title}: ${model.service}`}>
      <div data-region="scope-bar">
        <BenchHead
          frame={frame}
          line={false}
          title={selectedMs === null ? `How is ${model.service} doing?` : `How was it at ${time(selectedMs)}?`}
          say={
            <>
              {sentence(model, selected)}
              <span className={styles.scope}>
                {model.service} in {model.environment}, <span data-testid="investigation-window">{between}</span>
              </span>
            </>
          }
          actions={
            <>
              {paused && frozenAtMs !== null ? (
                <span className={styles.paused} data-testid="paused-indicator">
                  Paused at {time(frozenAtMs)}
                </span>
              ) : null}
              <GammaButton aria-pressed={paused} onClick={togglePause}>
                {paused ? <Play size={14} aria-hidden="true" /> : <Pause size={14} aria-hidden="true" />}
                {paused ? "Resume" : "Pause"}
              </GammaButton>
              {onRefresh ? (
                <GammaButton onClick={onRefresh}>
                  <RefreshCw size={14} aria-hidden="true" /> Look again
                </GammaButton>
              ) : null}
            </>
          }
        />
      </div>
      {model.errorMessage ? (
        <LineState kind="failed" title="The readings could not be read" className={styles.state}>
          {model.errorMessage}
        </LineState>
      ) : empty ? (
        <div role="status">
          <LineState kind="empty" title="Nothing came in this time" className={styles.state}>
            No readings and no requests came from {model.service}. That does not say it is well.
          </LineState>
        </div>
      ) : null}

      {model.latest ? (
        <p className={styles.latest} data-region="latest-strip">
          <b data-testid="latest-timestamp">Latest, {formatInvestigationTimeLabel(model.latest.timestampMs, model.timeZone)}</b>
          <span data-testid="latest-p95">slowest 5% {formatLatencyMs(model.latest.p95Ms)}</span>
          <span data-testid="latest-requests">{formatThroughputCompact(model.latest.requestsPerSec)}</span>
          <span data-testid="latest-5xx">{formatErrorRatioPct(model.latest.errorRatioPct)} failing</span>
          <span data-testid="metric-coverage-label">
            {model.metricCoverage.observedCount} of {model.metricCoverage.expectedCount} readings came
          </span>
        </p>
      ) : null}

      {nothing ? null : (
        <div data-region="tracks">
          <ServiceTracks
            model={model}
            shown={hovered ?? selected ?? model.latest}
            atMs={hoveredMs ?? selectedMs}
            selectedMs={selectedMs}
            label={`How slow, how busy and how much failed: ${model.service}, ${between}. Left and Right move by one reading, Enter keeps one, Escape lets it go.`}
            plotRef={plot}
            onHover={setHoveredMs}
            onSelect={setHeldMs}
            onKeyDown={onPlotKey}
          />
        </div>
      )}
      {missing ? <Note data-testid="missing-gap-summary">{missing}</Note> : null}

      <PageBody>
        <Columns widths="minmax(0, 1fr) minmax(0, 1.5fr)">
          <Section
            role="region"
            aria-label="The chosen minute"
            data-region="selected-inspector"
            title={selected ? <span data-testid="selected-timestamp">{formatInvestigationTimeLabel(selected.timestampMs, model.timeZone)}</span> : "One minute"}
            meta={
              selected ? (
                <StateMark kind={selected.available ? "ok" : "warn"} data-testid="selected-availability">
                  {selected.available ? "The reading came" : "No reading came"}
                </StateMark>
              ) : null
            }
            onKeyDown={(event) => {
              if (event.key !== "Escape") return
              event.preventDefault()
              clear()
            }}
          >
            {selected ? (
              <div data-testid="selected-readings">
                <Facts
                  items={[
                    { label: "Half took", value: formatLatencyMs(selected.p50Ms) },
                    { label: "Slowest 5%", value: formatLatencyMs(selected.p95Ms) },
                    { label: "Slowest 1%", value: formatLatencyMs(selected.p99Ms) },
                    { label: "Requests", value: formatThroughputExact(selected.requestsPerSec) },
                    { label: "Failing", value: formatErrorRatioPct(selected.errorRatioPct) },
                  ]}
                />
              </div>
            ) : (
              <Note>{outOfRange ? "The minute you had chosen is no longer in this time. Choose another on the drawing." : "Choose a minute on the drawing to keep its figures here."}</Note>
            )}
            <div className={styles.acts}>
              {selected ? (
                <>
                  <GammaButton size="sm" disabled={index <= 0} onClick={() => step(-1)}>
                    Earlier
                  </GammaButton>
                  <GammaButton size="sm" disabled={index >= model.grid.length - 1} onClick={() => step(1)}>
                    Later
                  </GammaButton>
                </>
              ) : null}
              {model.latest && selected !== model.latest ? (
                <GammaButton size="sm" variant="quiet" onClick={() => setHeldMs(latestMs)}>
                  Latest
                </GammaButton>
              ) : null}
              <GammaButton size="sm" variant="quiet" aria-expanded={showExact} onClick={() => setShowExact((open) => !open)}>
                {showExact ? "Hide every reading" : "Every reading"}
              </GammaButton>
              {selected ? (
                <GammaButton size="sm" variant="quiet" onClick={clear}>
                  Clear
                </GammaButton>
              ) : null}
            </div>
          </Section>
          <Traces model={model} onSelectTrace={onSelectTrace} />
        </Columns>
        {showExact ? <ExactData model={model} selected={selected} onSelect={setHeldMs} /> : null}
      </PageBody>
    </section>
  )
}
