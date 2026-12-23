import type { AlertRuleTestReport } from "../alert-testing"
import type { AlertRule } from "../alerting"
import { PlainTable, StateMark } from "../page/parts"
import { withUnit } from "./alert-words"
import { SignalLine } from "./signal-line"
import "../lazy-style-boundary.css?alerts"
import styles from "./alerts.module.css"

export function reportReadings(report: AlertRuleTestReport) {
  return report.sparklineTimestampsMs.map((timestampMs, index) => ({ timestampMs, value: report.sparklineValues[index] ?? null }))
}

function reportWords(report: AlertRuleTestReport, unit?: string): string {
  const { outcome, seriesBreakdown } = report
  if (outcome.value === undefined || seriesBreakdown.length === 0) return "The query answered, but with no numbers to check."
  const past = seriesBreakdown.filter((entry) => entry.breached).length
  const of = seriesBreakdown.length === 1 ? "The one series" : `${past} of ${seriesBreakdown.length} series`
  if (seriesBreakdown.length === 1) return `${of} reads ${withUnit(outcome.value, unit)}, ${past ? "past" : "within"} the limit.`
  return `${past ? of : `None of ${seriesBreakdown.length} series`} ${past === 1 || !past ? "is" : "are"} past the limit. The furthest reads ${withUnit(outcome.value, unit)}.`
}

/** What a rule's query read just now, series by series, against its limit. */
export function RuleReading({ report, rule }: { report: AlertRuleTestReport; rule: Pick<AlertRule, "operator" | "threshold" | "unit"> }) {
  if (report.error) {
    return (
      <p className={styles.problem} role="alert">
        The query failed. {report.error}
      </p>
    )
  }
  return (
    <div className={styles.stack}>
      <p className={styles.plain}>
        {reportWords(report, rule.unit)} <span className={styles.quiet}>Answered in {Math.round(report.durationMs)} ms.</span>
      </p>
      <SignalLine
        readings={reportReadings(report)}
        limit={rule.threshold}
        operator={rule.operator}
        unit={rule.unit}
        height={96}
        label="The reading over the last hour, against the limit"
      />
      {report.seriesBreakdown.length > 0 ? (
        <PlainTable label="Each series against the limit">
          <thead>
            <tr>
              <th scope="col">Series</th>
              <th scope="col" data-num>Now</th>
              <th scope="col" data-num>From the limit</th>
              <th scope="col">State</th>
            </tr>
          </thead>
          <tbody>
            {report.seriesBreakdown.map((entry) => (
              <tr key={entry.name}>
                <th scope="row" className={styles.code}>{entry.name}</th>
                <td data-num>{withUnit(entry.value, rule.unit)}</td>
                <td data-num>
                  {entry.deltaFromThreshold > 0 ? "+" : ""}
                  {withUnit(entry.deltaFromThreshold, rule.unit)}
                  {entry.headroomPct === null ? "" : ` (${entry.headroomPct > 0 ? "+" : ""}${entry.headroomPct}%)`}
                </td>
                <td>
                  <StateMark kind={entry.breached ? "fail" : "ok"}>{entry.breached ? "Past it" : "Within"}</StateMark>
                </td>
              </tr>
            ))}
          </tbody>
        </PlainTable>
      ) : null}
    </div>
  )
}
