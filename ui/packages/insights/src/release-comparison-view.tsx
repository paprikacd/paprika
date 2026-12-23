"use client"

import { useMemo, useState } from "react"
import { GammaButton } from "./gamma/button"
import { CountedTabs, Facts, PageBody, Section } from "./page/page"
import { Columns, PlainTable, StateMark, type MarkKind } from "./page/parts"
import {
  evaluateReleaseComparison,
  formatCohortCount,
  formatErrorPercent,
  formatLatencyMsValue,
  formatPercentagePoints,
  formatSignedCount,
  formatSignedLatencyMs,
  type CohortRole,
  type EligibilityCheckItem,
  type EvaluatedCohort,
  type ReleaseComparisonDrilldownContext,
  type ReleaseComparisonInput,
  type ReleaseComparisonResult,
} from "./release-comparison"
import { BenchHead, Caution, Figure, LineStart, Note, SubHead, type BenchFrame } from "./workbenches/bench"
import "./lazy-style-boundary.css?release-comparison-view"
import styles from "./release-comparison-view.module.css"

export interface ReleaseComparisonViewProps {
  input: ReleaseComparisonInput
  initialSelectedRole?: CohortRole
  onInspectPopulation?: (context: ReleaseComparisonDrilldownContext) => void
  onOpenRelatedEvidence?: (context: ReleaseComparisonDrilldownContext) => void
  frame?: BenchFrame
}

const CHECK_WORDS: Record<EligibilityCheckItem["id"], string> = {
  time_window: "Same minutes",
  route: "Same route",
  region: "Same place",
  version_identity: "Both releases named",
  units: "Same unit",
  percentile_aggregation: "Slowest 5% worked out alike",
  instrumentation: "Errors counted the same way",
  population_completeness: "Nobody left out",
}

const CHECK_MARKS: Record<EligibilityCheckItem["status"], { kind: MarkKind; word: string }> = {
  pass: { kind: "ok", word: "Yes" },
  review: { kind: "warn", word: "Check it" },
  fail: { kind: "fail", word: "No" },
}

const VERDICT: Record<ReleaseComparisonResult["eligibilityStatus"], { kind: MarkKind; words: string }> = {
  eligible: { kind: "ok", words: "Fair" },
  review_required: { kind: "warn", words: "Check first" },
  partial: { kind: "warn", words: "Partial coverage" },
  ineligible: { kind: "fail", words: "Not fair" },
}

/** Values that only repeat the mark. */
const PLAIN_VALUES = new Set(["Pass", "Verified", "Review", "Mismatch"])

/** The model writes a span as [09:41, 09:53) and a pair as "a vs b". */
const plain = (value: string) => value.replace(/\[([^,\]]+), ([^)]+)\)/g, "$1 to $2").replace(/ vs /g, " and ")

const nameOf = (cohort: EvaluatedCohort) => cohort.version || cohort.label

/** "one request in 16", from a share in percent. */
function oneIn(percent: number | null): string {
  if (percent === null) return "an unknown share of its requests"
  if (percent <= 0) return "none of its requests"
  const each = Math.round(100 / percent)
  return each <= 1 ? "nearly every request" : `one request in ${each.toLocaleString("en-US")}`
}

function sentence(result: ReleaseComparisonResult): string {
  const { control, canary, delta } = result
  if (!delta.errorRatioComparable) return "These two were not measured the same way, so there is no difference to give."
  const failing = `${nameOf(canary)} fails ${oneIn(canary.errorPercent)}, ${nameOf(control)} ${oneIn(control.errorPercent)}.`
  const review = result.checks.filter((check) => check.status !== "pass").length
  if (review === 0) return failing
  return `${failing} Check ${review === 1 ? "one thing" : `${review} things`} before you blame the release.`
}

/** The line reaches the split and goes two ways: each strand settles at the share of requests that failed. */
function Split({ control, canary, points, window }: { control: EvaluatedCohort; canary: EvaluatedCohort; points: number; window: string }) {
  const low = control.errorPercent ?? 0
  const high = canary.errorPercent ?? 0
  const top = Math.max(low, high, 0.0001)
  const y = (percent: number) => 218 - (percent / top) * 188
  const from = y(low)
  const to = y(high)
  const strand = `M96 ${from}C190 ${from} 200 ${to} 330 ${to}L1000 ${to}`
  return (
    <figure className={styles.split}>
      <div className={styles.plot}>
        <svg
          viewBox="0 0 1000 240"
          preserveAspectRatio="none"
          role="img"
          aria-label={`${formatErrorPercent(high)} of requests to ${nameOf(canary)} failed, against ${formatErrorPercent(low)} to ${nameOf(control)}`}
        >
          <path className={styles.gap} d={`${strand}L1000 ${from}L96 ${from}Z`} />
          <path className={styles.control} vectorEffect="non-scaling-stroke" d={`M0 ${from}L1000 ${from}`} />
          <path className={styles.canary} vectorEffect="non-scaling-stroke" d={strand} />
        </svg>
        <LineStart top={`${(from / 240) * 100}%`} />
        <span aria-hidden="true" className={styles.node} style={{ top: `${(from / 240) * 100}%` }} />
        <div className={styles.difference}>
          <Figure value={formatPercentagePoints(points).replace(/ pp$/, "")} size={104} data-testid="error-delta-verbose">
            {points < 0 ? "fewer" : "more"} failures in every 100 requests, from {window}
          </Figure>
        </div>
      </div>
      <figcaption className={styles.ends}>
        <span style={{ top: `${(to / 240) * 100}%` }} data-role="canary">
          {nameOf(canary)} at {formatErrorPercent(high)}
        </span>
        <span style={{ top: `${(from / 240) * 100}%` }}>
          {nameOf(control)} at {formatErrorPercent(low)}
        </span>
      </figcaption>
    </figure>
  )
}

function SideBySide({ result }: { result: ReleaseComparisonResult }) {
  const { control, canary, delta } = result
  return (
    <PlainTable label="The two releases side by side">
      <thead>
        <tr>
          <th scope="col">
            <span className={styles.away}>Measured</span>
          </th>
          <th scope="col" data-num>
            {nameOf(control)}
          </th>
          <th scope="col" data-num>
            {nameOf(canary)}
          </th>
          <th scope="col" data-num>
            Difference
          </th>
        </tr>
      </thead>
      <tbody>
        <tr>
          <th scope="row">Requests</th>
          <td data-num>{formatCohortCount(control.requests)}</td>
          <td data-num>{formatCohortCount(canary.requests)}</td>
          <td data-num />
        </tr>
        <tr>
          <th scope="row">Failed</th>
          <td data-num>{formatCohortCount(control.errors)}</td>
          <td data-num>{formatCohortCount(canary.errors)}</td>
          <td data-num data-testid="delta-errors">
            {formatSignedCount(delta.errorsDelta)}
          </td>
        </tr>
        <tr>
          <th scope="row">Share that failed</th>
          <td data-num data-testid="control-error-ratio">
            {formatErrorPercent(control.errorPercent)}
          </td>
          <td data-num data-testid="canary-error-ratio">
            {formatErrorPercent(canary.errorPercent)}
          </td>
          <td data-num data-testid="delta-error-pp">
            {delta.errorPercentagePoints === null ? "Not comparable" : `${formatPercentagePoints(delta.errorPercentagePoints).replace(/ pp$/, "")} points`}
          </td>
        </tr>
        <tr>
          <th scope="row">Slowest 5% took</th>
          <td data-num data-testid="control-p95">
            {formatLatencyMsValue(control.p95Ms, control.latencyUnit)}
          </td>
          <td data-num data-testid="canary-p95">
            {formatLatencyMsValue(canary.p95Ms, canary.latencyUnit)}
          </td>
          <td data-num data-testid="delta-p95">
            {delta.p95Comparable ? formatSignedLatencyMs(delta.p95DeltaMs, control.latencyUnit) : "Not comparable"}
          </td>
        </tr>
      </tbody>
    </PlainTable>
  )
}

function Endpoints({ result }: { result: ReleaseComparisonResult }) {
  return (
    <>
      <PlainTable label="Failures by route">
        <thead>
          <tr>
            <th scope="col">Route</th>
            <th scope="col" data-num>
              {nameOf(result.control)}
            </th>
            <th scope="col" data-num>
              {nameOf(result.canary)}
            </th>
            <th scope="col" data-num>
              Slowest 5%
            </th>
          </tr>
        </thead>
        <tbody>
          {result.endpointEvidence.map((row) => (
            <tr key={row.endpoint}>
              <td>
                <code>{row.endpoint}</code>
              </td>
              <td data-num>{formatErrorPercent(row.controlErrorPct)}</td>
              <td data-num>
                <b>{formatErrorPercent(row.canaryErrorPct)}</b>
              </td>
              <td data-num>
                {formatLatencyMsValue(row.controlP95Ms).replace(/ ms$/, "")} then {formatLatencyMsValue(row.canaryP95Ms)}
              </td>
            </tr>
          ))}
        </tbody>
      </PlainTable>
      <Note>Example routes. They do not add up to the total.</Note>
    </>
  )
}

/** Two releases under the same requests: how far apart they are, and whether it is fair to compare them. */
export function ReleaseComparisonView({ input, initialSelectedRole = "canary", onInspectPopulation, onOpenRelatedEvidence, frame }: ReleaseComparisonViewProps) {
  const result = useMemo(() => evaluateReleaseComparison(input), [input])
  const [role, setRole] = useState<CohortRole>(initialSelectedRole)
  const { control, canary, delta, scope } = result
  const chosen = role === "control" ? control : canary
  const passed = result.checks.filter((check) => check.status === "pass").length
  const verdict = VERDICT[result.eligibilityStatus]
  const drawn = delta.errorPercentagePoints !== null

  const context: ReleaseComparisonDrilldownContext = {
    scope,
    window: result.window,
    selectedRole: role,
    controlVersion: control.version,
    canaryVersion: canary.version,
    eligibilityStatus: result.eligibilityStatus,
  }

  return (
    <section aria-label={`Release comparison: ${scope.service}`} data-eligibility={result.eligibilityStatus}>
      <BenchHead
        frame={frame}
        line={!drawn}
        title={`${nameOf(canary)} against ${nameOf(control)}`}
        say={
          <>
            {sentence(result)}
            <span className={styles.scope}>
              {[scope.service, scope.environment, scope.region, scope.route].filter(Boolean).join(", ")}. {plain(result.windowLabel)}
            </span>
          </>
        }
        actions={
          onInspectPopulation || onOpenRelatedEvidence ? (
            <>
              {onOpenRelatedEvidence ? <GammaButton onClick={() => onOpenRelatedEvidence(context)}>Open related evidence</GammaButton> : null}
              {onInspectPopulation ? <GammaButton onClick={() => onInspectPopulation(context)}>Look at its requests</GammaButton> : null}
            </>
          ) : undefined
        }
      />
      {drawn ? <Split control={control} canary={canary} points={delta.errorPercentagePoints!} window={plain(result.windowLabel)} /> : null}
      {result.eligibilityStatus === "ineligible" ? <Caution stop>These two cannot be compared as they are. What does not match is listed below.</Caution> : null}
      <PageBody>
        <Columns widths="minmax(0, 1.3fr) minmax(0, 1.1fr) minmax(0, 1fr)" className={styles.columns}>
          <Section title="Side by side">
            <SideBySide result={result} />
            <Note>Each release&apos;s slowest 5% is its own figure. It is never averaged across instances.</Note>
            {result.endpointEvidence.length > 0 ? (
              <>
                <SubHead>Where they part</SubHead>
                <Endpoints result={result} />
              </>
            ) : null}
          </Section>
          <Section
            title="Is it a fair comparison?"
            meta={
              <StateMark kind={verdict.kind} data-testid="eligibility-status-badge" data-state={result.eligibilityStatus}>
                {verdict.words}, {passed} of {result.checks.length}
              </StateMark>
            }
          >
            <ul className={styles.checks} data-testid="eligibility-checklist">
              {[...result.checks]
                .sort((a, b) => Number(a.status === "pass") - Number(b.status === "pass"))
                .map((check) => (
                  <li key={check.id}>
                    <StateMark kind={CHECK_MARKS[check.status].kind}>
                      {CHECK_WORDS[check.id]}
                      <span className={styles.away}>: {CHECK_MARKS[check.status].word}</span>
                    </StateMark>
                    {PLAIN_VALUES.has(check.value) ? null : <span>{plain(check.value)}</span>}
                    {check.reason && check.status !== "pass" ? <p>{check.reason}</p> : null}
                  </li>
                ))}
            </ul>
          </Section>
          <Section aria-label="The chosen release">
            <CountedTabs<CohortRole>
              label="Release"
              value={role}
              options={[
                { value: "canary", label: nameOf(canary) },
                { value: "control", label: nameOf(control) },
              ]}
              onChange={setRole}
            />
            <div data-testid="selected-population-details" className={styles.facts}>
              <Facts
                items={[
                  { label: "Role", value: chosen.label },
                  { label: "Version", value: chosen.version || "Not named" },
                  { label: "Requests", value: formatCohortCount(chosen.requests) },
                  { label: "Failed", value: `${formatCohortCount(chosen.errors)}, ${formatErrorPercent(chosen.errorPercent)}` },
                  { label: "Slowest 5%", value: formatLatencyMsValue(chosen.p95Ms, chosen.latencyUnit) },
                  { label: "Worked out from", value: chosen.p95Provenance.replace(/_/g, " ") },
                  { label: "Counted", value: chosen.completenessDetail ?? chosen.completeness },
                  { label: "Service", value: scope.service },
                  { label: "Runs on", value: [scope.environment, scope.region].filter(Boolean).join(", ") },
                  { label: "Route", value: scope.route },
                  { label: "Between", value: plain(result.windowLabel) },
                ]}
              />
            </div>
            <Note>A gap is not a cause. Looking here does not approve or promote a release.</Note>
          </Section>
        </Columns>
      </PageBody>
    </section>
  )
}
