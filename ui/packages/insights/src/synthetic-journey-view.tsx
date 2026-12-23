"use client"

import { useMemo, useState } from "react"
import { ExternalLink } from "lucide-react"
import { GammaButton } from "./gamma/button"
import { Facts, PageBody, Section } from "./page/page"
import { Columns, PlainTable, Segments, StateMark } from "./page/parts"
import {
  evaluateJourneyComparisonEligibility,
  formatStepDuration,
  getAuthorizedSanitizedArtifacts,
  getVerifiedTraceLink,
  reconcileJourneyStepDurations,
  summarizeSyntheticJourneys,
  type JourneyLedgerResult,
  type JourneyScheduleManifest,
  type JourneyStepRecord,
  type JourneyTraceLink,
  type RecordedJourneyRun,
} from "./synthetic-journey"
import { BenchHead, Caution, Choices, Note, SubHead, type BenchFrame } from "./workbenches/bench"
import { startedAt, tookWords, Tries } from "./workbenches/tries"
import "./lazy-style-boundary.css?synthetic-journey-view"
import styles from "./synthetic-journey-view.module.css"

export interface SyntheticJourneyViewProps {
  runs: readonly RecordedJourneyRun[]
  scheduleManifest?: JourneyScheduleManifest | null
  locationOrder?: readonly string[]
  initialSelectedRunId?: string
  onOpenVerifiedTrace?: (traceLink: JourneyTraceLink, run: RecordedJourneyRun) => void
  frame?: BenchFrame
}

const ALL = ""
const failedStepOf = (run: RecordedJourneyRun) => run.steps.find((step) => step.status === "failed") ?? null

function sentence(ledger: JourneyLedgerResult, runs: readonly RecordedJourneyRun[]): string {
  const { executedRuns: ran, failedRuns: failed, missingRuns: missing } = ledger
  if (ran === 0) return "No try has run yet."
  const never = missing ? `${missing === 1 ? "one" : missing} never ran` : ""
  if (failed === 0) return `Yes. All ${ran} tries got through${never ? `, but ${never}` : ""}.`
  const stops = [...new Set(runs.filter((run) => run.outcome === "failed").map((run) => failedStepOf(run)?.name))]
  const where = stops.length === 1 && stops[0] ? ` at ${stops[0]}` : ""
  const word = failed === ran ? "No." : failed / ran <= 0.2 ? "Mostly." : "Often not."
  return `${word} ${failed} of ${ran} tries stopped${where}${never ? `, and ${never}` : ""}.`
}

/** The chosen try along its own line, each step as long as it took. Steps it never reached have no length to give. */
function StepLine({ run }: { run: RecordedJourneyRun }) {
  const total = Math.max(1, run.elapsedMs)
  const part = (step: JourneyStepRecord) => (step.durationMs === null ? undefined : `${Math.max(4, (step.durationMs / total) * 100)} 1 0`)
  return (
    <ol className={styles.steps} data-testid="journey-step-waterfall">
      {run.steps.map((step) => (
        <li key={step.order} data-status={step.status} style={{ flex: part(step) }} data-testid={step.status === "not_run" ? `step-not-run-${step.name}` : undefined}>
          <b>{step.name}</b>
          <i aria-hidden="true" />
          <span>{formatStepDuration(step)}</span>
          {step.errorMessage || step.errorCode ? <em>{step.errorMessage ?? step.errorCode}</em> : null}
        </li>
      ))}
    </ol>
  )
}

function ChosenTry({ run, runs, onOpenVerifiedTrace }: { run: RecordedJourneyRun; runs: readonly RecordedJourneyRun[]; onOpenVerifiedTrace: SyntheticJourneyViewProps["onOpenVerifiedTrace"] }) {
  const stopped = failedStepOf(run)
  const good = runs.find((other) => other.outcome === "passed" && other.location === run.location && other.runId !== run.runId)
  const fair = good ? evaluateJourneyComparisonEligibility(good, run) : null
  const sums = reconcileJourneyStepDurations(run)
  const kept = getAuthorizedSanitizedArtifacts(run)
  const trace = getVerifiedTraceLink(run)
  return (
    <Section
      role="region"
      aria-label="The chosen try"
      title={`${run.location}, ${startedAt(run)}`}
      meta={<StateMark kind={run.outcome === "passed" ? "ok" : "fail"}>{run.outcome === "passed" ? "Through" : stopped ? `Stopped at ${stopped.name}` : "Failed"}</StateMark>}
      actions={
        trace ? (
          onOpenVerifiedTrace ? (
            <GammaButton size="sm" variant="quiet" onClick={() => onOpenVerifiedTrace(trace, run)}>
              <ExternalLink size={13} aria-hidden="true" /> Trace {trace.traceId}
            </GammaButton>
          ) : (
            <span className={styles.trace}>
              Trace <code>{trace.traceId}</code>
            </span>
          )
        ) : null
      }
    >
      <StepLine run={run} />
      <p className={styles.total} data-testid="selected-run-elapsed">
        <b>{tookWords(run.elapsedMs)}</b> in all
      </p>
      {sums.reconciles ? null : <Caution>{sums.error}</Caution>}
      {good ? (
        <div data-testid="healthy-run-comparison">
          <Note>
            A good try from {good.location} for comparison, {startedAt(good)}: {good.steps.map(formatStepDuration).join(", ")}. {tookWords(good.elapsedMs)} in all.
            {fair && !fair.eligible ? ` They are not quite alike: ${fair.mismatches.join(" ")}` : ""}
          </Note>
        </div>
      ) : null}
      <Columns className={styles.evidence}>
        <Facts
          items={[
            { label: "Outcome", value: run.keyOutcome },
            { label: "Run", value: <code>{run.runId}</code> },
            { label: "Journey", value: `${run.journeyId} ${run.journeyVersion}` },
            { label: "Checked by", value: run.assertionRevision },
            { label: "Browser", value: `${run.browserVersion}, ${run.runnerVersion}` },
          ]}
        />
        <div data-testid="retained-evidence-panel">
          <SubHead>What came back</SubHead>
          {kept.length === 0 ? (
            <Note>Nothing was kept from this try.</Note>
          ) : (
            kept.map((item) => (
              <div key={item.id}>
                <p>{item.label}</p>
                {item.sanitizedPayload ? <pre>{JSON.stringify(item.sanitizedPayload, null, 2)}</pre> : null}
              </div>
            ))
          )}
        </div>
      </Columns>
    </Section>
  )
}

/** A scripted visit made again and again: whether it got through, how long it took, and where it stopped. */
export function SyntheticJourneyView({ runs, scheduleManifest, locationOrder, initialSelectedRunId, onOpenVerifiedTrace, frame }: SyntheticJourneyViewProps) {
  const ledger = useMemo(() => summarizeSyntheticJourneys(runs, scheduleManifest, locationOrder), [runs, scheduleManifest, locationOrder])
  const [place, setPlace] = useState(ALL)
  const [picked, setPicked] = useState(initialSelectedRunId ?? null)
  const failures = runs.filter((run) => run.outcome === "failed")
  const chosen = runs.find((run) => run.runId === picked) ?? failures[0] ?? runs[0] ?? null
  const shown = place === ALL ? runs : runs.filter((run) => run.location === place)
  const places = place === ALL ? ledger.locations : ledger.locations.filter((item) => item.location === place)
  const journeys = [...new Set(runs.map((run) => run.journeyId))]
  const next = failures.length > 0 ? failures[(failures.findIndex((run) => run.runId === chosen?.runId) + 1) % failures.length]! : null

  return (
    <section aria-label="A scripted visit" data-traffic-class={ledger.trafficClass} data-schedule-coverage-known={ledger.scheduleCoverageKnown ? "true" : "false"}>
      <BenchHead
        frame={frame}
        line={false}
        title={journeys.length === 1 ? `Can people get through ${journeys[0]}?` : "Can people get through?"}
        say={sentence(ledger, runs)}
        actions={
          next && (failures.length > 1 || next !== chosen) ? (
            <GammaButton
              onClick={() => {
                setPicked(next.runId)
                if (place !== ALL) setPlace(next.location)
              }}
            >
              Next failed try
            </GammaButton>
          ) : null
        }
      />
      <Choices>
        {ledger.locations.length > 1 ? (
          <Segments
            label="Place"
            value={place}
            onChange={setPlace}
            options={[{ value: ALL, label: "All places" }, ...ledger.locations.map((item) => ({ value: item.location, label: item.location }))]}
          />
        ) : null}
        <span data-testid="test-traffic-badge">Test traffic, not people</span>
        <span data-testid="journey-totals">
          {ledger.scheduledRuns === null ? "How many were due is not known" : `${ledger.scheduledRuns} due`}, {ledger.executedRuns} ran, {ledger.passedRuns} through, {ledger.failedRuns} failed,{" "}
          {ledger.missingRuns === null ? "missing ones not known" : `${ledger.missingRuns} did not run`}
        </span>
      </Choices>
      {ledger.scheduleCoverageKnown ? null : <Note data-testid="missing-schedule-notice">The source does not say how often this should run, so a try that never ran would not show here.</Note>}
      <Tries runs={shown} places={places} chosen={chosen?.runId ?? null} onChoose={(run) => setPicked(run.runId)} />
      <PageBody>
        <Columns widths="minmax(0, 1.7fr) minmax(0, 1fr)">
          {chosen ? <ChosenTry run={chosen} runs={runs} onOpenVerifiedTrace={onOpenVerifiedTrace} /> : <Note>No try has run yet.</Note>}
          <Section title="Tries" meta={`${shown.length}`}>
            <div className={styles.list}>
              <PlainTable label="Every try">
                <thead>
                  <tr>
                    <th scope="col">Started</th>
                    <th scope="col">From</th>
                    <th scope="col">Outcome</th>
                    <th scope="col" data-num>
                      Took
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {[...shown].reverse().map((run) => (
                    <tr key={run.runId} data-chosen={run.runId === chosen?.runId}>
                      <td>
                        <button type="button" aria-pressed={run.runId === chosen?.runId} onClick={() => setPicked(run.runId)}>
                          {startedAt(run)}
                        </button>
                      </td>
                      <td>{run.location}</td>
                      <td>
                        <StateMark kind={run.outcome === "passed" ? "ok" : run.outcome === "failed" ? "fail" : "wait"}>
                          {run.outcome === "passed" ? "Through" : run.outcome === "failed" ? "Failed" : "Did not run"}
                        </StateMark>
                      </td>
                      <td data-num>{run.outcome === "missing" ? "" : tookWords(run.elapsedMs)}</td>
                    </tr>
                  ))}
                </tbody>
              </PlainTable>
            </div>
          </Section>
        </Columns>
        <Note>These tries are only read here. Starting or changing one is done where it is set up.</Note>
      </PageBody>
    </section>
  )
}
