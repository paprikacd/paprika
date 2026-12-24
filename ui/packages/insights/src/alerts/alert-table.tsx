import { Fragment, useState, type ReactNode } from "react"
import { ChevronDown, ChevronRight } from "lucide-react"
import type { AlertRuleGroup } from "../alert-grouping"
import type { AlertRule } from "../alerting"
import { formatApplicationRef } from "../application-unification"
import { GammaActionMenu, type GammaActionMenuItem } from "../gamma/action-menu"
import { PlainTable, StateMark, type MarkKind } from "../page/parts"
import { alertSpans, clock, SEVERITY_WORDS, standingOf, standingWords, stateWord, type AlertStanding } from "./alert-words"
import "../lazy-style-boundary.css?alerts"
import styles from "./alerts.module.css"

const HOUR = 3_600_000
const LANE_HOURS = 4

export const STANDING_MARKS: Record<AlertStanding, MarkKind> = {
  firing: "fail",
  close: "warn",
  failed: "warn",
  fine: "ok",
  quiet: "wait",
  off: "wait",
  unchecked: "wait",
}

/** When a rule was not fine in the last hours, from its own record of changes. */
function Lane({ rule, fromMs, toMs }: { rule: AlertRule; fromMs: number; toMs: number }) {
  const { spans, knownFromMs } = alertSpans(rule, fromMs, toMs)
  const share = (at: number) => `${((at - fromMs) / (toMs - fromMs)) * 100}%`
  const width = (from: number, to: number) => `${((to - from) / (toMs - fromMs)) * 100}%`
  const words = spans.map((span) => `${stateWord(span.state)} from ${clock(span.startMs, toMs)} to ${span.endMs >= toMs ? "now" : clock(span.endMs, toMs)}`)
  if (knownFromMs === null) words.unshift("Not checked yet")
  else if (knownFromMs > fromMs) words.unshift(`Nothing on record before ${clock(knownFromMs, toMs)}`)
  const text = words.length ? words.join(". ") : `No change in the last ${LANE_HOURS} hours`
  return (
    <span className={styles.lane} role="img" aria-label={text} title={text}>
      {knownFromMs === null || knownFromMs > fromMs ? (
        <i data-state="unknown" style={{ left: 0, width: width(fromMs, knownFromMs ?? toMs) }} />
      ) : null}
      {spans.map((span) => (
        <i key={`${span.state}-${span.startMs}`} data-state={span.state} style={{ left: share(span.startMs), width: width(span.startMs, span.endMs) }} />
      ))}
    </span>
  )
}

function groupWords(group: AlertRuleGroup): string {
  const parts = [`${group.rules.length} ${group.rules.length === 1 ? "rule" : "rules"}`]
  if (group.firingCount) parts.push(`${group.firingCount} firing`)
  if (group.pendingCount) parts.push(`${group.pendingCount} close`)
  if (group.silencedCount) parts.push(`${group.silencedCount} quiet`)
  return parts.join(", ")
}

export function AlertTable({
  groups,
  grouped,
  nowMs,
  openId,
  onOpen,
  menuFor,
  closer,
}: {
  groups: readonly AlertRuleGroup[]
  grouped: boolean
  nowMs: number
  /** The rule shown in full under its row. */
  openId: string | null
  onOpen: (rule: AlertRule) => void
  menuFor: (rule: AlertRule) => GammaActionMenuItem[]
  closer: (rule: AlertRule) => ReactNode
}) {
  const [folded, setFolded] = useState<Record<string, boolean>>({})
  const fromMs = nowMs - LANE_HOURS * HOUR
  const row = (rule: AlertRule, key: string) => {
    const standing = standingOf(rule, nowMs)
    const open = openId === rule.id
    return (
      <Fragment key={key}>
        <tr className={styles.row}>
          <th scope="row">
            <button type="button" className={styles.name} onClick={() => onOpen(rule)}>{rule.name}</button>
            <small className={styles.narrow}>{SEVERITY_WORDS[rule.severity]}{rule.application ? `, ${formatApplicationRef(rule.application)}` : ""}</small>
          </th>
          <td className={styles.wide}>{rule.application ? formatApplicationRef(rule.application) : "None"}</td>
          <td className={styles.wide}>{SEVERITY_WORDS[rule.severity]}</td>
          <td>
            <StateMark kind={STANDING_MARKS[standing]}>{standingWords(rule, nowMs)}</StateMark>
          </td>
          <td className={styles.wide}><Lane rule={rule} fromMs={fromMs} toMs={nowMs} /></td>
          <td data-num><GammaActionMenu label={`Actions for ${rule.name}`} items={menuFor(rule)} /></td>
        </tr>
        {open ? (
          <tr className={styles.closer}>
            <td colSpan={6}>{closer(rule)}</td>
          </tr>
        ) : null}
      </Fragment>
    )
  }
  return (
    <PlainTable label="Alert rules">
      <thead>
        <tr>
          <th scope="col">Rule</th>
          <th scope="col" className={styles.wide}>Application</th>
          <th scope="col" className={styles.wide}>Matters</th>
          <th scope="col">State</th>
          <th scope="col" className={styles.wide}>
            <span className={styles.times} aria-label={`The last ${LANE_HOURS} hours`}>
              {[4, 3, 2, 1].map((hours) => <span key={hours}>{clock(nowMs - hours * HOUR, nowMs).split(", ").at(-1)}</span>)}
              <span>now</span>
            </span>
          </th>
          <th scope="col" aria-label="Actions" />
        </tr>
      </thead>
      {groups.map((group) => (
        <tbody key={group.id}>
          {grouped ? (
            <tr className={styles.group}>
              <th scope="rowgroup" colSpan={6}>
                <button type="button" aria-expanded={!folded[group.id]} onClick={() => setFolded((current) => ({ ...current, [group.id]: !current[group.id] }))}>
                  {folded[group.id] ? <ChevronRight size={16} aria-hidden="true" /> : <ChevronDown size={16} aria-hidden="true" />}
                  {group.label}
                </button>
                <span>{groupWords(group)}</span>
              </th>
            </tr>
          ) : null}
          {folded[group.id] && grouped ? null : group.rules.map((rule) => row(rule, `${group.id}/${rule.id}`))}
        </tbody>
      ))}
    </PlainTable>
  )
}
