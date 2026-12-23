import type { AlertRuleTestReport } from "../alert-testing"
import type { AlertRule } from "../alerting"
import { computeRuleRollupStats } from "../alert-grouping"
import { formatApplicationRef, type ApplicationRef } from "../application-unification"
import { GammaButton } from "../gamma/button"
import { Facts, Section } from "../page/page"
import { Columns } from "../page/parts"
import { TagBadge } from "../tag-badge"
import { CHANNEL_WORDS, conditionWords, withUnit } from "./alert-words"
import { MarkOnCharts, RuleMessage } from "./rule-message"
import { RuleReading } from "./rule-reading"
import "../lazy-style-boundary.css?alerts"
import styles from "./alerts.module.css"

/** The parts of a rule that the table has no room for. */
export function RuleFacts({
  rule,
  source,
  dashboard,
  onOpenApplication,
  onOpenDashboard,
  onTag,
}: {
  rule: AlertRule
  source: string
  dashboard?: string
  onOpenApplication?: (ref: ApplicationRef) => void
  onOpenDashboard?: () => void
  /** Turns a tag into a filter where there is a list to filter. */
  onTag?: (tag: string) => void
}) {
  const { grouping } = rule
  const rollup = computeRuleRollupStats(rule)
  const items = [
    { label: "Fires when", value: conditionWords(rule) },
    { label: "Last read", value: rule.lastValue === undefined ? "Nothing yet" : `${withUnit(rule.lastValue, rule.unit)}${rule.lastSeries ? `, ${rule.lastSeries}` : ""}` },
    { label: "Source", value: source },
    { label: "Tells", value: rule.channels.length ? rule.channels.map((c) => CHANNEL_WORDS[c]).join(", ") : "Nobody" },
    {
      label: "One message for",
      value: grouping?.groupBy.length
        ? `each ${grouping.groupBy.join(", ")}, again after ${grouping.repeatIntervalMinutes ?? 60} min${grouping.deduplicate === false ? ", repeats counted" : ""}`
        : "the rule, again after 60 min",
    },
    ...(rollup.totalOccurrences > 0
      ? [{ label: "Seen", value: `${rollup.totalOccurrences} times in ${rollup.totalInstances} series, ${rollup.suppressedDuplicates} not sent again` }]
      : []),
    { label: "Marks charts", value: rule.emitChartEvents ? "Yes" : "No" },
    { label: "Owner", value: rule.owner || rule.labels.team || "Nobody named" },
    {
      label: "Application",
      value: rule.application ? (
        onOpenApplication ? (
          <button type="button" className={styles.link} onClick={() => onOpenApplication(rule.application!)}>{formatApplicationRef(rule.application)}</button>
        ) : formatApplicationRef(rule.application)
      ) : "None",
    },
    ...(dashboard
      ? [{
          label: "Dashboard",
          value: onOpenDashboard ? <button type="button" className={styles.link} onClick={onOpenDashboard}>{dashboard}</button> : dashboard,
        }]
      : []),
    ...(rule.runbookSteps?.length ? [{ label: "What to do", value: `${rule.runbookSteps.length} steps` }] : []),
    ...(rule.tags?.length
      ? [{
          label: "Tags",
          value: (
            <span className={styles.tags}>
              {rule.tags.map((tag) => <TagBadge key={tag} tag={tag} size="sm" onClick={onTag ? () => onTag(tag) : undefined} />)}
            </span>
          ),
        }]
      : []),
  ]
  return (
    <div className={styles.stack}>
      {rule.description ? <p className={styles.plain}>{rule.description}</p> : null}
      <Facts items={items} />
      <pre className={styles.codeBlock}>{rule.query}</pre>
    </div>
  )
}

/** A rule in full under its row: what it is, what it reads now, and what it would say. */
export function RuleCloser({
  report,
  reading,
  onRead,
  onTryPast,
  ...facts
}: Parameters<typeof RuleFacts>[0] & {
  report?: AlertRuleTestReport
  /** The query is running. */
  reading: boolean
  onRead: () => void
  onTryPast: () => void
}) {
  const { rule, source } = facts
  return (
    <Columns widths="minmax(0, 1fr) minmax(0, 1.3fr) minmax(0, 1fr)">
      <Section title="The rule">
        <RuleFacts {...facts} />
      </Section>
      <Section title="What it reads" actions={<GammaButton size="sm" loading={reading} onClick={onRead}>Read again</GammaButton>}>
        {rule.lastError ? <p className={styles.problem}>The last check failed. {rule.lastError}</p> : null}
        {report ? <RuleReading report={report} rule={rule} /> : <p className={styles.quiet} role="status">{reading ? `Asking ${source}.` : "Not read yet."}</p>}
      </Section>
      <Section title="What it says">
        <div className={styles.stack}>
          <RuleMessage rule={rule} />
          <div className={styles.actions}>
            <MarkOnCharts rule={rule} />
            <GammaButton variant="quiet" onClick={onTryPast}>Try it on the past</GammaButton>
          </div>
        </div>
      </Section>
    </Columns>
  )
}
