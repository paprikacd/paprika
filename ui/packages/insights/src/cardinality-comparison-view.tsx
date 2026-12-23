"use client"

import { useMemo, useState } from "react"
import {
  compareCardinalitySnapshots,
  projectLabelOmission,
  serializeSeriesIdentity,
  type CardinalityCaptureSnapshot,
  type CardinalityComparisonResult,
  type CardinalityMetricDiff,
  type LabelCollisionProjection,
} from "./cardinality-comparison"
import { Facts, PageBody, Section } from "./page/page"
import { Columns, Field, PlainTable, StateMark, TabbedSection } from "./page/parts"
import { BenchHead, Caution, Figure, Note, SubHead, type BenchFrame } from "./workbenches/bench"
import { SeriesArea } from "./workbenches/series-area"
import "./lazy-style-boundary.css?cardinality-comparison-view"
import styles from "./cardinality-comparison-view.module.css"

export interface CardinalityComparisonViewProps {
  before: CardinalityCaptureSnapshot
  after: CardinalityCaptureSnapshot
  initialOmittedLabel?: string
  /** Inside another view: no page name, and the console's line stays where it is. */
  embedded?: boolean
  frame?: BenchFrame
}

const whole = (n: number) => n.toLocaleString("en-US")
const signed = (n: number) => (n > 0 ? `+${whole(n)}` : whole(n))

function clock(iso: string): string {
  const at = new Date(iso)
  return Number.isNaN(at.getTime()) ? iso : at.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" })
}

function titleOf({ eligibility, beforeTotalSeries, afterTotalSeries }: CardinalityComparisonResult): string {
  if (eligibility === "ineligible_scope") return "These counts are of different things"
  if (eligibility === "lower_bound_only") return `At least ${whole(afterTotalSeries)} series`
  const delta = afterTotalSeries - beforeTotalSeries
  if (delta === 0) return "No extra series"
  return `${whole(Math.abs(delta))} ${delta > 0 ? "extra" : "fewer"} series`
}

/** The label whose number of values rose most in the metric that grew most. Only what both counts report. */
function culprit(result: CardinalityComparisonResult, top: CardinalityMetricDiff | undefined): { label: string; from: number; to: number } | null {
  if (!top) return null
  const now = result.after.metrics.find((metric) => metric.metric === top.metric)?.distinctLabelValues ?? {}
  const was = result.before.metrics.find((metric) => metric.metric === top.metric)?.distinctLabelValues ?? {}
  const rises = Object.entries(now)
    .map(([label, to]) => ({ label, from: was[label] ?? 0, to }))
    .filter((entry) => entry.to > entry.from)
    .sort((a, b) => b.to - b.from - (a.to - a.from))
  return rises[0] ?? null
}

function sentence(result: CardinalityComparisonResult, top: CardinalityMetricDiff | undefined): string {
  if (result.eligibility === "ineligible_scope") return "The two counts come from different sources, so they are not compared."
  if (result.eligibility === "lower_bound_only") return "The count stopped at its limit, so there may be more, and the growth is not known."
  if (!top || !top.deltaSeries) return `Both counts found ${whole(result.afterTotalSeries)}.`
  const label = culprit(result, top)
  const grew = `${top.metric} grew the most, by ${whole(top.deltaSeries)}.`
  return label ? `${grew} Its label ${label.label} has ${whole(label.to)} values, up from ${whole(label.from)}.` : grew
}

function Metrics({
  result,
  chosen,
  onChoose,
}: {
  result: CardinalityComparisonResult
  chosen: string
  onChoose: (metric: string) => void
}) {
  return (
    <PlainTable label="Series of every metric">
      <thead>
        <tr>
          <th scope="col">Metric</th>
          <th scope="col" data-num>
            {clock(result.before.capturedAtUTC)}
          </th>
          <th scope="col" data-num>
            {clock(result.after.capturedAtUTC)}
          </th>
          <th scope="col" data-num>
            Grew by
          </th>
        </tr>
      </thead>
      <tbody>
        {result.metricDiffs.map((row) => (
          <tr key={row.metric} data-chosen={row.metric === chosen}>
            <td>
              <button type="button" aria-pressed={row.metric === chosen} onClick={() => onChoose(row.metric)}>
                <code>{row.metric}</code>
              </button>
            </td>
            <td data-num>{whole(row.beforeSeries)}</td>
            <td data-num>
              <b>{whole(row.afterSeries)}</b>
            </td>
            <td data-num>{row.deltaSeries === null ? "Not known" : signed(row.deltaSeries)}</td>
          </tr>
        ))}
      </tbody>
      <tfoot>
        <tr data-testid="cardinality-total-row">
          <th scope="row">All of them</th>
          <td data-num>{whole(result.beforeTotalSeries)}</td>
          <td data-num>{whole(result.afterTotalSeries)}</td>
          <td data-num data-testid="cardinality-growth">
            {result.growthPercent === null
              ? "Not known"
              : `${signed(result.afterTotalSeries - result.beforeTotalSeries)}, ${result.growthPercent > 0 ? "+" : ""}${result.growthPercent}%`}
          </td>
        </tr>
      </tfoot>
    </PlainTable>
  )
}

function Labels({ result, metric }: { result: CardinalityComparisonResult; metric: string }) {
  const was = result.before.metrics.find((item) => item.metric === metric)?.distinctLabelValues ?? {}
  const now = result.after.metrics.find((item) => item.metric === metric)?.distinctLabelValues ?? {}
  const names = [...new Set([...Object.keys(was), ...Object.keys(now)])].sort((a, b) => (now[b] ?? 0) - (now[a] ?? 0))
  if (names.length === 0) return <Note>The counts do not say which labels this metric has.</Note>
  return (
    <PlainTable label={`Values of each label of ${metric}`}>
      <thead>
        <tr>
          <th scope="col">Label</th>
          <th scope="col" data-num>
            Values at {clock(result.before.capturedAtUTC)}
          </th>
          <th scope="col" data-num>
            At {clock(result.after.capturedAtUTC)}
          </th>
        </tr>
      </thead>
      <tbody>
        {names.map((name) => (
          <tr key={name}>
            <td>
              <code>{name}</code>
            </td>
            <td data-num>{was[name] === undefined ? "Not there" : whole(was[name])}</td>
            <td data-num>{now[name] === undefined ? "Not there" : whole(now[name])}</td>
          </tr>
        ))}
      </tbody>
    </PlainTable>
  )
}

/** What leaving one label out would fold together. It is worked out from the series themselves, never from totals. */
function LeftOut({ projection, label, metric }: { projection: LabelCollisionProjection; label: string; metric: string }) {
  if (projection.allInputRows === 0) {
    return <Note>These counts hold totals only, not the series themselves, so what a label adds cannot be worked out from them.</Note>
  }
  const chosen = projection.perMetric.find((item) => item.metric === metric) ?? projection.perMetric[0]
  const group = chosen?.collisionGroups[0]
  return (
    <>
      <PlainTable label={label ? `Series without ${label}` : "Series with every label"}>
        <thead>
          <tr>
            <th scope="col">Metric</th>
            <th scope="col" data-num>
              Now
            </th>
            <th scope="col" data-num>
              Without it
            </th>
            <th scope="col" data-num>
              Would go
            </th>
          </tr>
        </thead>
        <tbody>
          {projection.perMetric.map((item) => (
            <tr key={item.metric} data-chosen={item.metric === chosen?.metric}>
              <td>
                <code>{item.metric}</code>
              </td>
              <td data-num>{whole(item.inputRows)}</td>
              <td data-num>{whole(item.projectedKeys)}</td>
              <td data-num>{item.excessRows > 0 ? whole(item.excessRows) : "None"}</td>
            </tr>
          ))}
        </tbody>
        <tfoot>
          <tr data-testid="projection-total-row">
            <th scope="row">All of them</th>
            <td data-num>{whole(projection.allInputRows)}</td>
            <td data-num>{whole(projection.allProjectedKeys)}</td>
            <td data-num>{whole(projection.totalExcessRows)}</td>
          </tr>
        </tfoot>
      </PlainTable>
      {chosen && group ? (
        <div data-testid="collision-detail-inspector">
          <Note>
            In {chosen.metric}, {whole(chosen.collisionGroupCount)} groups would each become one series. One of them:
          </Note>
          <ul className={styles.identities} data-testid="colliding-source-identities">
            {group.sourceIdentities.map((identity) => (
              <li key={serializeSeriesIdentity(identity)}>
                <code>{serializeSeriesIdentity(identity)}</code>
              </li>
            ))}
          </ul>
          <Note>
            become <code>{group.projectedKey}</code>
          </Note>
        </div>
      ) : label && chosen ? (
        <Note>
          Nothing in {chosen.metric} would fold together without {label}.
        </Note>
      ) : null}
      <Note>Leaving a label out here is a trial. Nothing changes in the source, and it does not say that the result would still be right.</Note>
    </>
  )
}

const COUNTED: Record<CardinalityComparisonResult["eligibility"], { kind: "ok" | "warn" | "fail"; words: string }> = {
  eligible_exact: { kind: "ok", words: "Counted in full" },
  lower_bound_only: { kind: "warn", words: "Stopped at a limit, so at least this many" },
  ineligible_scope: { kind: "fail", words: "Not the same source" },
}

/** How many series there were and are, and which label makes them. */
export function CardinalityComparisonView({ before, after, initialOmittedLabel = "request_id", embedded = false, frame }: CardinalityComparisonViewProps) {
  const result = useMemo(() => compareCardinalitySnapshots(before, after), [before, after])
  const top = [...result.metricDiffs].sort((a, b) => (b.deltaSeries ?? 0) - (a.deltaSeries ?? 0))[0]
  const [omitted, setOmitted] = useState(() =>
    result.availableLabels.includes(initialOmittedLabel) ? initialOmittedLabel : (culprit(result, top)?.label ?? ""),
  )
  const [picked, setPicked] = useState<string | null>(null)
  const metric = result.metricDiffs.some((row) => row.metric === picked) ? picked! : (top?.metric ?? "")
  const projection = useMemo(() => projectLabelOmission(after, omitted ? [omitted] : []), [after, omitted])
  const counted = COUNTED[result.eligibility]
  const comparable = result.eligibility !== "ineligible_scope"

  const badge = (
    <StateMark kind={counted.kind} data-testid="cardinality-completeness-badge">
      {counted.words}
    </StateMark>
  )

  return (
    <section aria-label="Label counts compared" data-eligibility={result.eligibility}>
      {embedded ? (
        <div className={styles.inner}>
          <SubHead>{titleOf(result)}</SubHead>
          <p>{sentence(result, top)}</p>
        </div>
      ) : (
        <BenchHead frame={frame} line={!comparable} title={titleOf(result)} say={sentence(result, top)} />
      )}
      {comparable ? (
        <>
          <div className={styles.top}>
            <Figure value={whole(result.afterTotalSeries)} size={embedded ? 56 : 104}>
              series at {clock(after.capturedAtUTC)}. There were {whole(result.beforeTotalSeries)} at {clock(before.capturedAtUTC)}
            </Figure>
            <Field label="Leave out a label" hint="A trial, to see how much would go.">
              <select value={omitted} onChange={(event) => setOmitted(event.target.value)}>
                <option value="">None</option>
                {result.availableLabels.map((label) => (
                  <option key={label} value={label}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <SeriesArea result={result} projection={projection.allInputRows > 0 ? projection : null} omitted={omitted} top={top?.metric} entry={!embedded} />
        </>
      ) : (
        <Caution stop>
          One count is of {before.scope.matcher} in {before.scope.environment}, the other of {after.scope.matcher} in {after.scope.environment}.
        </Caution>
      )}
      <PageBody>
        <Columns widths={embedded ? "minmax(0, 1fr)" : "minmax(0, 1.35fr) minmax(0, 1fr)"}>
          <Section title="Every metric" meta={badge}>
            <Metrics result={result} chosen={metric} onChoose={setPicked} />
          </Section>
          <TabbedSection
            label="About the chosen metric"
            tabs={[
              { id: "without", label: omitted ? `Without ${omitted}` : "With every label", content: <LeftOut projection={projection} label={omitted} metric={metric} /> },
              { id: "labels", label: "Its labels", content: <Labels result={result} metric={metric} /> },
              {
                id: "counted",
                label: "How it was counted",
                content: (
                  <>
                    <div data-testid="capture-inventory-details">
                      <Facts
                        items={[
                          { label: "Source", value: after.scope.provider },
                          { label: "Series of", value: <code>{after.scope.matcher}</code> },
                          { label: "Before", value: `${before.label}, ${whole(result.beforeTotalSeries)}` },
                          { label: "After", value: `${after.label}, ${whole(result.afterTotalSeries)}` },
                          { label: "Counted", value: counted.words },
                          ...(after.readerCapApplied ? [{ label: "Limit", value: `${whole(after.readerCapApplied)} series` }] : []),
                        ]}
                      />
                    </div>
                  </>
                ),
              },
            ]}
          />
        </Columns>
        <Note>A live count is bounded to 1,000 returned series. A pair of counts brought in as JSON is compared in full.</Note>
      </PageBody>
    </section>
  )
}
