"use client"

import { useMemo, useState } from "react"
import { GammaButton } from "./gamma/button"
import {
  EVIDENCE_COVERAGE_STATES,
  formatSamplingCoverageSummary,
  type EvidenceConclusionItem,
  type EvidenceCoverageCell,
  type EvidenceCoverageMatrix,
  type EvidenceCoverageTrack,
} from "./evidence-coverage"
import { Facts, PageBody, Section } from "./page/page"
import { Columns, PlainTable, Segments, TabbedSection } from "./page/parts"
import { BenchHead, Choices, Note, SubHead, type BenchFrame } from "./workbenches/bench"
import { CoverageMark, CoverageMarks, type CoverageChoice } from "./workbenches/coverage-marks"
import { coverageSentence, coverageStretches, COVERAGE_WORDS, expectationWords, spanUTC } from "./workbenches/coverage-words"
import "./lazy-style-boundary.css?evidence-coverage-view"
import styles from "./evidence-coverage-view.module.css"

export interface EvidenceCoverageViewProps {
  matrix: EvidenceCoverageMatrix
  /** Optional initial mode ("matrix" or "table"). */
  initialView?: "matrix" | "table"
  frame?: BenchFrame
}

function samplingWords(track: EvidenceCoverageTrack): string {
  if (!track.sampling) return expectationWords(track)
  const { policyText, coverageText } = formatSamplingCoverageSummary(track.sampling)
  return `Set to keep ${policyText}. How many really came: ${coverageText.toLowerCase()}`
}

function ExactList({ matrix }: { matrix: EvidenceCoverageMatrix }) {
  const stretches = useMemo(() => coverageStretches(matrix), [matrix])
  return (
    <div className={styles.list}>
      <PlainTable label="What came, as a list">
        <thead>
          <tr>
            <th scope="col">Source</th>
            <th scope="col">Between, UTC</th>
            <th scope="col">What came</th>
            <th scope="col">What was due</th>
            <th scope="col">Asked with</th>
          </tr>
        </thead>
        <tbody>
          {stretches.map((row) => (
            <tr key={row.key} data-exact-row={row.track.id}>
              <td>
                {row.track.service} {row.track.signal}
              </td>
              <td>{spanUTC(row.startMs, row.endMs)}</td>
              <td>
                <span className={styles.state}>
                  <CoverageMark state={row.state} />
                  {COVERAGE_WORDS[row.state]}
                </span>
              </td>
              <td>{samplingWords(row.track)}</td>
              <td>{row.track.query ? <code>{row.track.query}</code> : "Not asked"}</td>
            </tr>
          ))}
        </tbody>
      </PlainTable>
    </div>
  )
}

function Clues({ items, chosen, onChoose }: { items: readonly EvidenceConclusionItem[]; chosen: string | null; onChoose: (item: EvidenceConclusionItem) => void }) {
  if (items.length === 0) return <Note>Nothing here.</Note>
  return (
    <ul className={styles.clues}>
      {items.map((item) => (
        <li key={item.id}>
          <button type="button" aria-pressed={item.id === chosen} data-evidence-kind={item.kind} onClick={() => onChoose(item)}>
            {item.text}
          </button>
        </li>
      ))}
    </ul>
  )
}

/** What each source gave, step by step, so that silence, a failed query and a real zero are never taken for each other. */
export function EvidenceCoverageView({ matrix, initialView = "matrix", frame }: EvidenceCoverageViewProps) {
  const [mode, setMode] = useState(initialView)
  const [held, setHeld] = useState<(CoverageChoice & { scopeKey: string }) | null>(null)
  // A choice belongs to the scope it was made in.
  const choice = held?.scopeKey === matrix.scopeKey ? held : null
  const track = choice ? matrix.tracks.find((item) => item.id === choice.trackId) : undefined
  const cell =
    choice && track
      ? (choice.cellBinIndex === null ? track.cells.find((item) => item.startMs >= choice.startMs && item.startMs < choice.endMs) : track.cells[choice.cellBinIndex]) ?? track.cells[0]
      : undefined

  const chooseCell = (from: EvidenceCoverageTrack, picked: EvidenceCoverageCell) => {
    // A step inside a hole stands for the whole hole.
    const hole = picked.state === "missing_expected" ? from.missingExpectedIntervals.find((gap) => picked.startMs >= gap.startMs && picked.endMs <= gap.endMs) : undefined
    setHeld({
      scopeKey: matrix.scopeKey,
      trackId: from.id,
      startMs: hole?.startMs ?? picked.startMs,
      endMs: hole?.endMs ?? picked.endMs,
      cellBinIndex: picked.binIndex,
      conclusionId: null,
    })
  }

  const chooseClue = (item: EvidenceConclusionItem) => {
    if (choice?.conclusionId === item.id) return setHeld(null)
    if (!item.trackId || !matrix.tracks.some((candidate) => candidate.id === item.trackId)) return
    setHeld({
      scopeKey: matrix.scopeKey,
      trackId: item.trackId,
      startMs: item.highlightStartMs ?? matrix.windowStartMs,
      endMs: item.highlightEndMs ?? matrix.windowEndMs,
      cellBinIndex: null,
      conclusionId: item.id,
    })
  }

  const step = Math.round(matrix.binMs / 60_000)
  const measured = matrix.tracks.find((item) => item.expectation.kind === "expected_bins")
  const sampled = matrix.tracks.find((item) => item.sampling !== undefined)
  const never = [...new Set(matrix.tracks.filter((item) => item.instrumentation === "uninstrumented").map((item) => item.service))]
  const present = EVIDENCE_COVERAGE_STATES.filter((state) => matrix.tracks.some((item) => item.cells.some((entry) => entry.state === state)))
  const clues = (kind: EvidenceConclusionItem["kind"]) => matrix.conclusions.filter((item) => item.kind === kind)
  const clueTab = (id: string, label: string, kind: EvidenceConclusionItem["kind"]) => ({
    id,
    label,
    count: clues(kind).length,
    content: <Clues items={clues(kind)} chosen={choice?.conclusionId ?? null} onChoose={chooseClue} />,
  })

  return (
    <section aria-label="What is covered" data-evidence-coverage-view="">
      <BenchHead frame={frame} line={mode === "table"} title="What do we actually know?" say={coverageSentence(matrix)} />
      <Choices>
        <Segments
          label="How to show it"
          value={mode}
          onChange={setMode}
          options={[
            { value: "matrix", label: "Marks" },
            { value: "table", label: "Exact list" },
          ]}
        />
        <span>{[matrix.scope.service, matrix.scope.environment, matrix.scope.region, matrix.scope.route].filter(Boolean).join(", ")}</span>
        <span>
          {spanUTC(matrix.windowStartMs, matrix.windowEndMs)} UTC, in steps of {step} min
        </span>
        {measured ? (
          <span data-metrics-coverage-summary="">
            {measured.receivedBins} of {measured.expectedBins} steps of metrics came
          </span>
        ) : null}
      </Choices>
      {mode === "matrix" ? (
        <>
          <CoverageMarks matrix={matrix} choice={choice} onChoose={chooseCell} onClear={() => setHeld(null)} />
          <ul className={styles.key} aria-label="What the marks mean">
            {present.map((state) => (
              <li key={state}>
                <CoverageMark state={state} />
                {COVERAGE_WORDS[state]}
              </li>
            ))}
          </ul>
        </>
      ) : (
        <ExactList matrix={matrix} />
      )}
      <PageBody>
        <Columns>
          <Section
            role="region"
            aria-label="The chosen source"
            data-provenance-inspector=""
            title={cell ? COVERAGE_WORDS[cell.state] : "One source"}
            actions={
              choice ? (
                <GammaButton variant="quiet" onClick={() => setHeld(null)}>
                  Clear
                </GammaButton>
              ) : null
            }
          >
            {choice && track && cell ? (
              <Facts
                items={[
                  { label: "Service", value: track.service },
                  { label: "Signal", value: track.signal },
                  { label: "Between", value: `${spanUTC(choice.startMs, choice.endMs)} UTC` },
                  ...(cell.detail ? [{ label: "Detail", value: cell.detail }] : []),
                  ...(cell.failureCode ? [{ label: "Error", value: cell.failureCode }] : []),
                  { label: "What was due", value: expectationWords(track) },
                  ...(track.providerId ? [{ label: "Asked", value: track.providerId }] : []),
                  ...(track.query ? [{ label: "With", value: <code>{track.query}</code> }] : []),
                ]}
              />
            ) : (
              <Note>Choose a mark, or one of the findings, to see what was asked and what came.</Note>
            )}
            {sampled ? (
              <div className={styles.extra} data-trace-sampling-section="">
                <SubHead>Traces</SubHead>
                <Facts
                  items={[
                    { label: "Set to keep", value: formatSamplingCoverageSummary(sampled.sampling!).policyText },
                    { label: "How many really came", value: formatSamplingCoverageSummary(sampled.sampling!).coverageText },
                  ]}
                />
              </div>
            ) : null}
            {never.length > 0 ? (
              <div className={styles.extra} data-external-dependencies-section="">
                <SubHead>Not collected</SubHead>
                <p>{never.join(", ")}. Nothing here says how {never.length === 1 ? "it is" : "they are"} doing.</p>
              </div>
            ) : null}
          </Section>
          <TabbedSection
            label="What follows from it"
            tabs={[clueTab("missing", "Missing", "missing_evidence"), clueTab("seen", "Seen", "observed"), clueTab("cause", "Possible cause", "candidate_explanation")]}
          />
        </Columns>
      </PageBody>
    </section>
  )
}
