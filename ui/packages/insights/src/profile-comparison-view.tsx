"use client"

import { useMemo, useState, type ReactNode } from "react"
import { Facts, PageBody, Section } from "./page/page"
import { Columns, PlainTable, Segments, TabbedSection } from "./page/parts"
import {
  compareProfiles,
  formatCpuSeconds,
  formatMsPerRequest,
  formatSharePct,
  formatSignedCpuSeconds,
  formatSignedPercent,
  formatSignedPercentagePoints,
  type ProfileCaptureInput,
  type ProfileComparisonResult,
  type ProfileFrameComparisonRow,
  type ProfileNormalizationMode,
} from "./profile-comparison"
import { BenchHead, Caution, Choices, Figure, Note, type BenchFrame } from "./workbenches/bench"
import { CallBlocks, type BlockSide } from "./workbenches/call-blocks"
import "./lazy-style-boundary.css?profile-comparison-view"
import styles from "./profile-comparison-view.module.css"

export interface ProfileComparisonViewProps {
  control: ProfileCaptureInput
  canary: ProfileCaptureInput
  initialNormalization?: ProfileNormalizationMode
  initialSelectedFrame?: string
  /** Set when an older result is shown because a newer one could not be read. */
  liveSourceStatus?: {
    state: "idle" | "loading" | "ready" | "stale_error" | "unavailable"
    message?: string
  }
  frame?: BenchFrame
  actions?: ReactNode
  /** Choices about the source, shown beside the view's own. */
  controls?: ReactNode
  /** A last section, such as what to compare. */
  settings?: ReactNode
}

const SOURCE_WORDS: Record<ProfileComparisonResult["sourceKind"], string> = {
  imported: "Brought in, not live",
  live: "Read from the live source",
  mixed: "One brought in, one live",
}

const MEASURES: { value: ProfileNormalizationMode; label: string; words: string }[] = [
  { value: "share", label: "Share", words: "Share of all samples, in points" },
  { value: "cpu_time", label: "Time", words: "Samples and processor seconds" },
  { value: "per_request", label: "Each request", words: "Milliseconds for each request" },
]

const plus = (n: number) => `${n > 0 ? "+" : ""}${n.toLocaleString("en-US")}`
const both = (a: ReactNode, b: ReactNode, change: ReactNode) => (
  <>
    {a}, then {b} ({change})
  </>
)

const subjectOf = (capture: ProfileCaptureInput) => (capture.profileType === "cpu" ? "processor time" : capture.profileType === "goroutines" ? "goroutines" : "memory")

function sentence(result: ProfileComparisonResult): string {
  const { control, canary, totals } = result
  if (!result.compatible) return "These two profiles measure different things, so there is no difference to give."
  const each = totals.perRequestChangePercent
  const change = each ?? totals.relativeCpuChangePercent
  if (change === null) return `${control.label} has no samples to compare with.`
  const what = `${subjectOf(canary)}${each === null ? "" : " for each request"}`
  if (Math.abs(change) < 0.05) return `${canary.label} uses as much ${what} as ${control.label}.`
  const top = [...result.exclusiveRows].sort((a, b) => (change > 0 ? b.deltaCpuSeconds - a.deltaCpuSeconds : a.deltaCpuSeconds - b.deltaCpuSeconds))[0]
  const uses = `${canary.label} uses ${Math.abs(Number(change.toFixed(1)))}% ${change > 0 ? "more" : "less"} ${what} than ${control.label}.`
  return top ? `${uses} Most of the ${change > 0 ? "growth" : "drop"} is in ${top.frameLabel}.` : uses
}

function measured(row: ProfileFrameComparisonRow, mode: ProfileNormalizationMode) {
  if (mode === "share")
    return {
      was: formatSharePct(row.controlSharePercent),
      now: formatSharePct(row.canarySharePercent),
      change: plus(Number(row.deltaSharePercentagePoints.toFixed(1))),
      delta: row.deltaSharePercentagePoints,
    }
  if (mode === "per_request")
    return {
      was: formatMsPerRequest(row.controlMsPerRequest),
      now: formatMsPerRequest(row.canaryMsPerRequest),
      change: row.deltaMsPerRequest === null ? "Not known" : `${plus(row.deltaMsPerRequest)} ms`,
      delta: row.deltaMsPerRequest ?? 0,
    }
  return {
    was: `${row.controlExclusiveSamples} samples`,
    now: `${row.canaryExclusiveSamples} samples`,
    change: formatSignedCpuSeconds(row.deltaCpuSeconds),
    delta: row.deltaCpuSeconds,
  }
}

function Functions({
  result,
  mode,
  chosen,
  onChoose,
}: {
  result: ProfileComparisonResult
  mode: ProfileNormalizationMode
  chosen: string | null
  onChoose: (row: ProfileFrameComparisonRow) => void
}) {
  const rows = result.exclusiveRows.map((row) => ({ row, ...measured(row, mode) })).sort((a, b) => Math.abs(b.delta) - Math.abs(a.delta))
  const most = Math.max(1e-9, ...rows.map((item) => Math.abs(item.delta)))
  const { totals } = result
  return (
    <PlainTable label="Every function, its own time">
      <thead>
        <tr>
          <th scope="col">Function</th>
          <th scope="col" className={styles.barHead}>
            <span>less</span>
            <span>more</span>
          </th>
          <th scope="col" data-num>
            Before
          </th>
          <th scope="col" data-num>
            After
          </th>
          <th scope="col" data-num>
            Difference
          </th>
        </tr>
      </thead>
      <tbody>
        {rows.map(({ row, was, now, change, delta }) => (
          <tr key={row.frameKey} data-chosen={row.frameKey === chosen}>
            <td>
              <button type="button" aria-pressed={row.frameKey === chosen} onClick={() => onChoose(row)}>
                <code>{row.frameLabel}</code>
              </button>
              {row.unmatchedIn ? <small className={styles.only}>{row.unmatchedIn === "control" ? "Not there before" : "Not there after"}</small> : null}
            </td>
            <td className={styles.barCell}>
              <i data-kind={delta < 0 ? "less" : "more"} style={{ width: `${(Math.abs(delta) / most) * 48}%` }} />
            </td>
            <td data-num>{was}</td>
            <td data-num>{now}</td>
            <td data-num>
              <b>{change}</b>
            </td>
          </tr>
        ))}
      </tbody>
      <tfoot>
        <tr data-testid="exclusive-totals-row">
          <th scope="row">All of it</th>
          <td className={styles.barCell} />
          <td data-num>
            {totals.controlExclusiveSamples.toLocaleString("en-US")} samples, {formatCpuSeconds(totals.controlCpuSeconds)}
          </td>
          <td data-num>
            {totals.canaryExclusiveSamples.toLocaleString("en-US")} samples, {formatCpuSeconds(totals.canaryCpuSeconds)}
          </td>
          <td data-num>{formatSignedPercent(totals.relativeCpuChangePercent)}</td>
        </tr>
      </tfoot>
    </PlainTable>
  )
}

function ThisFunction({ row }: { row: ProfileFrameComparisonRow }) {
  return (
    <div data-testid="selected-frame-inspector">
      <h3 className={styles.chosen}>
        <code>{row.frameLabel}</code>
      </h3>
      <Facts
        items={[
          {
            label: "Its own time",
            value: both(formatCpuSeconds(row.controlCpuSeconds), formatCpuSeconds(row.canaryCpuSeconds), formatSignedCpuSeconds(row.deltaCpuSeconds)),
          },
          { label: "Change", value: formatSignedPercent(row.relativeCpuChangePercent) },
          { label: "Samples", value: both(row.controlExclusiveSamples, row.canaryExclusiveSamples, plus(row.deltaExclusiveSamples)) },
          {
            label: "Share",
            value: (
              <>
                {formatSharePct(row.controlSharePercent)}, then {formatSharePct(row.canarySharePercent)}{" "}
                <span className={styles.quiet}>{formatSignedPercentagePoints(row.deltaSharePercentagePoints, true)}</span>
              </>
            ),
          },
          { label: "With what it calls", value: `${row.controlInclusiveSamples}, then ${row.canaryInclusiveSamples} samples` },
          ...(row.rawAddress ? [{ label: "Address", value: <code>{row.rawAddress}</code> }] : []),
          { label: "Called through", value: <code data-testid="selected-call-path">{row.callPath.join(" / ")}</code> },
        ]}
      />
    </div>
  )
}

function HowMeasured({ result, mode }: { result: ProfileComparisonResult; mode: ProfileNormalizationMode }) {
  const { control, canary } = result
  return (
    <>
      <Facts
        items={[
          { label: "Before", value: `${control.label}, ${control.sourceLabel}` },
          { label: "After", value: `${canary.label}, ${canary.sourceLabel}` },
          { label: "Shown as", value: MEASURES.find((item) => item.value === mode)!.words },
          { label: "Recorded for", value: `${control.captureDurationSeconds} s, then ${canary.captureDurationSeconds} s` },
          { label: "Requests", value: `${control.requests?.toLocaleString("en-US") ?? "Not reported"}, then ${canary.requests?.toLocaleString("en-US") ?? "not reported"}` },
          { label: "One sample is", value: `${control.sampleWeightMs} ms, then ${canary.sampleWeightMs} ms` },
        ]}
      />
      <Note>
        Each function&apos;s own time adds up to the whole.{" "}
        {result.inclusiveParentRows.length > 0 ? `${result.inclusiveParentRows.map((row) => row.frameLabel).slice(0, 6).join(", ")} only call others, so they are not in the table.` : ""}
      </Note>
    </>
  )
}

/** Two profiles of the same program: which functions take more of the processor, and which take less. */
export function ProfileComparisonView({
  control,
  canary,
  initialNormalization = "share",
  initialSelectedFrame,
  liveSourceStatus,
  frame,
  actions,
  controls,
  settings,
}: ProfileComparisonViewProps) {
  const result = useMemo(() => compareProfiles(control, canary), [control, canary])
  const [mode, setMode] = useState(initialNormalization)
  const [side, setSide] = useState<BlockSide>("difference")
  const [picked, setPicked] = useState<string | null>(null)
  const { totals } = result
  const change = totals.perRequestChangePercent ?? totals.relativeCpuChangePercent
  const biggest = [...result.exclusiveRows].sort((a, b) => Math.abs(b.deltaCpuSeconds) - Math.abs(a.deltaCpuSeconds))[0]
  const chosen =
    result.exclusiveRows.find((row) => row.frameKey === picked) ?? result.exclusiveRows.find((row) => row.frameKey === initialSelectedFrame) ?? biggest ?? null

  return (
    <section aria-label="Two profiles compared" data-compatible={result.compatible ? "true" : "false"} data-source-kind={result.sourceKind} data-normalization={mode}>
      <BenchHead frame={frame} line={!result.compatible} title={`Where ${subjectOf(canary)} goes`} say={sentence(result)} actions={actions} />
      <Choices>
        {result.compatible ? (
          <Segments<BlockSide>
            label="Which profile to draw"
            value={side}
            onChange={setSide}
            options={[
              { value: "difference", label: "Difference" },
              { value: "canary", label: "After" },
              { value: "control", label: "Before" },
            ]}
          />
        ) : null}
        {controls}
        {frame?.example ? null : <span data-testid="profile-source-badge">{SOURCE_WORDS[result.sourceKind]}</span>}
      </Choices>
      {liveSourceStatus?.state === "stale_error" || liveSourceStatus?.state === "unavailable" ? (
        <Caution stop data-testid="live-source-status-banner">
          {liveSourceStatus.message ?? "The live source could not be read. This is the last result that could."}
        </Caution>
      ) : null}
      {result.issues.map((issue) => (
        <Caution key={issue.code} stop={issue.severity === "blocking"} data-testid={`profile-issue-${issue.code}`}>
          {issue.message}
        </Caution>
      ))}
      {result.compatible ? (
        <>
          <CallBlocks control={control} canary={canary} rows={result.exclusiveRows} side={side} chosen={chosen?.frameKey ?? null} onChoose={(row) => setPicked(row.frameKey)} />
          <div className={styles.whole} data-testid="estimated-cpu-per-request">
            <Figure value={formatSignedPercent(change)} size={80}>
              {totals.perRequestChangePercent === null
                ? `in all. ${formatCpuSeconds(totals.controlCpuSeconds)} before, ${formatCpuSeconds(totals.canaryCpuSeconds)} after`
                : `for each request. ${formatMsPerRequest(totals.controlMsPerRequest)} before, ${formatMsPerRequest(totals.canaryMsPerRequest)} after`}
            </Figure>
            {side === "difference" ? (
              <p className={styles.key}>
                <span data-kind="more">grew</span>
                <span data-kind="less">shrank</span>
                <span data-kind="same">about the same</span>
              </p>
            ) : null}
          </div>
        </>
      ) : null}
      <PageBody>
        {result.compatible ? (
          <Columns widths="minmax(0, 1.8fr) minmax(0, 1fr)">
            <Section
              title="Every function, its own time"
              actions={
                <Segments
                  label="Measure"
                  value={mode}
                  onChange={setMode}
                  options={MEASURES.filter((item) => item.value !== "per_request" || result.perRequestAvailable)}
                />
              }
            >
              <p className={styles.measure} data-testid="active-normalization-label">
                {MEASURES.find((item) => item.value === mode)!.words}
              </p>
              <Functions result={result} mode={mode} chosen={chosen?.frameKey ?? null} onChoose={(row) => setPicked(row.frameKey)} />
            </Section>
            <TabbedSection
              label="About this profile"
              tabs={[
                { id: "function", label: "This function", content: chosen ? <ThisFunction row={chosen} /> : <Note>No function took any time.</Note> },
                { id: "measured", label: "How it was measured", content: <HowMeasured result={result} mode={mode} /> },
              ]}
            />
          </Columns>
        ) : (
          <Section title="How they were measured">
            <HowMeasured result={result} mode={mode} />
          </Section>
        )}
        {settings}
      </PageBody>
    </section>
  )
}
