import { useState } from "react"
import { computeRuleRollupStats } from "./alert-grouping"
import type { AlertRule } from "./alerting"
import { formatApplicationRef, type ApplicationRef } from "./application-unification"
import type { CorrelatedAlertNode, EventCorrelationNode } from "./event-correlation"
import { eventWhen, kindName } from "./event-parts"
import { plainReason } from "./event-timeline"
import { GammaButton } from "./gamma/button"
import { formatFocusWindowShort, type EventDashboardTarget } from "./incident-focus"
import { Mark, type MarkKind } from "./page/controls"
import { Facts, Section } from "./page/page"
import type { Dashboard } from "./schema"
import type { ObservationWindow } from "./time-window"
import "./lazy-style-boundary.css?event-parts"
import parts from "./event-parts.module.css"
import "./lazy-style-boundary.css?events-view"
import styles from "./events-view.module.css"

const STATE: Record<AlertRule["state"], { word: string; mark: MarkKind }> = {
  firing: { word: "Firing", mark: "critical" },
  pending: { word: "About to fire", mark: "warning" },
  silenced: { word: "Silenced", mark: "unknown" },
  normal: { word: "Quiet", mark: "ok" },
}
const SOURCES = { manual: "a person", alert: "an alert", deploy: "a deploy", system: "the system", webhook: "a webhook" } as const
const OPERATORS = { ">": "over", ">=": "at or over", "<": "under", "<=": "at or under", "==": "at", "!=": "not at" } as Record<string, string>

type OpenDashboard = (
  dashboardId: string,
  app?: ApplicationRef,
  options?: { window?: ObservationWindow; extraVariables?: Record<string, string>; service?: string },
) => void

/** One event in full: what it was, and where to look at it. */
export function EventStory({
  node,
  dashboards,
  tagFilter,
  onTag,
  onToggleDashboard,
  onEdit,
  onDelete,
  onOpenApplication,
  onOpenDashboard,
}: {
  node: EventCorrelationNode
  dashboards: readonly Dashboard[]
  tagFilter: string | null
  onTag: (tag: string) => void
  onToggleDashboard: (dashboardId: string) => void
  onEdit: () => void
  onDelete: () => void
  onOpenApplication?: (ref: ApplicationRef) => void
  onOpenDashboard: OpenDashboard
}) {
  const [choosing, setChoosing] = useState(false)
  const { event, application, focusWindow } = node
  const primary = node.dashboards[0]
  const open = (target: EventDashboardTarget) =>
    onOpenDashboard(target.dashboard.id, application, { window: focusWindow, service: event.service ?? application?.name })
  const range = formatFocusWindowShort(focusWindow)
  return (
    <Section title={event.title} data-event-story={event.id}>
      {event.description ? <p className={styles.description}>{event.description}</p> : null}
      <Facts
        className={styles.facts}
        items={[
          { label: "Kind", value: `${kindName(event.category)}, ${event.severity}` },
          { label: "When", value: eventWhen(event) },
          ...(application || event.service
            ? [{
                label: "For",
                value: application && onOpenApplication ? (
                  <button type="button" className={styles.link} onClick={() => onOpenApplication(application)}>{formatApplicationRef(application)}</button>
                ) : application ? formatApplicationRef(application) : event.service,
              }]
            : []),
          ...(event.service && application && event.service !== application.name ? [{ label: "Service", value: event.service }] : []),
          { label: "Recorded by", value: [event.author, SOURCES[event.source]].filter(Boolean).join(", through ") },
          ...(event.tags.length
            ? [{
                label: "Tags",
                value: (
                  <span className={styles.tags}>
                    {event.tags.map((tag) => (
                      <button key={tag} type="button" className={styles.tag} aria-pressed={tagFilter === tag.toLowerCase()} title={`Only events tagged ${tag}`} onClick={() => onTag(tag.toLowerCase())}>{tag}</button>
                    ))}
                  </span>
                ),
              }]
            : []),
        ]}
      />
      <div className={styles.acts}>
        {primary ? <GammaButton onClick={() => open(primary)}>See it on {primary.dashboard.title}</GammaButton> : null}
        <GammaButton variant="quiet" aria-expanded={choosing} onClick={() => setChoosing((on) => !on)}>
          {choosing ? "Done choosing" : "Choose dashboards"}
        </GammaButton>
        <GammaButton variant="quiet" aria-label={`Edit event ${event.title}`} onClick={onEdit}>Edit</GammaButton>
        <GammaButton variant="quiet" aria-label={`Delete event ${event.title}`} onClick={onDelete}>Delete</GammaButton>
      </div>
      {choosing ? (
        <div className={styles.choices} role="group" aria-label="Dashboards that show this event" data-event-dashboard-mapper="">
          {dashboards.map((dashboard) => (
            <label key={dashboard.id} className={parts.check}>
              <input type="checkbox" checked={node.mappedDashboardIds.includes(dashboard.id)} onChange={() => onToggleDashboard(dashboard.id)} />
              <span>{dashboard.title}</span>
            </label>
          ))}
        </div>
      ) : (
        <ul className={styles.boards} role="list" aria-label="Where to look">
          {node.dashboards.map((target) => (
            <li key={target.dashboard.id}>
              <button type="button" className={styles.link} onClick={() => open(target)}>{target.dashboard.title}</button>
              <span>{[target.isExplicit ? "drawn on its charts" : "through the application", opensWith(target, range)].join(", ")}</span>
            </li>
          ))}
        </ul>
      )}
    </Section>
  )
}

function opensWith(target: EventDashboardTarget, range?: string): string {
  const values = Object.entries(target.variables).map(([name, value]) => `${name} ${value}`)
  return ["opens", range ? `at ${range}` : undefined, values.length ? `with ${values.join(" and ")}` : undefined].filter(Boolean).join(" ")
}

/** The alerts that go with an event: found by application, service, tags and time, or pinned by hand. */
export function EventAlerts({
  node,
  alertRules,
  onTogglePin,
  onOpenAlert,
  onOpenDashboard,
}: {
  node: EventCorrelationNode
  alertRules: readonly AlertRule[]
  onTogglePin: (ruleId: string) => void
  onOpenAlert?: (alertId: string, app?: ApplicationRef) => void
  onOpenDashboard: OpenDashboard
}) {
  const [pinning, setPinning] = useState(false)
  const pinned = node.event.linkedAlertIds ?? []
  return (
    <Section
      title="Alerts that go with it"
      actions={alertRules.length ? (
        <GammaButton size="sm" variant="quiet" aria-expanded={pinning} onClick={() => setPinning((on) => !on)}>{pinning ? "Done" : "Pin another"}</GammaButton>
      ) : undefined}
    >
      {pinning ? (
        <div className={styles.choices} role="group" aria-label="Alerts pinned to this event" data-event-alert-linker="">
          {alertRules.map((rule) => (
            <label key={rule.id} className={parts.check}>
              <input type="checkbox" checked={pinned.includes(rule.id)} onChange={() => onTogglePin(rule.id)} />
              <span>{rule.name}, {STATE[rule.state].word.toLowerCase()}</span>
            </label>
          ))}
        </div>
      ) : null}
      {node.correlatedAlerts.length ? (
        <ul className={styles.alerts} role="list">
          {node.correlatedAlerts.map((alert) => (
            <AlertBeside key={alert.rule.id} alert={alert} node={node} onUnpin={() => onTogglePin(alert.rule.id)} onOpenAlert={onOpenAlert} onOpenDashboard={onOpenDashboard} />
          ))}
        </ul>
      ) : (
        <p className={styles.none}>No alert shares its application, service, tags or dashboards. You can pin one yourself.</p>
      )}
    </Section>
  )
}

function AlertBeside({
  alert: { rule, reasons, dashboards, isExplicit },
  node,
  onUnpin,
  onOpenAlert,
  onOpenDashboard,
}: {
  alert: CorrelatedAlertNode
  node: EventCorrelationNode
  onUnpin: () => void
  onOpenAlert?: (alertId: string, app?: ApplicationRef) => void
  onOpenDashboard: OpenDashboard
}) {
  const app = rule.application ?? node.application
  const unit = rule.unit ? ` ${rule.unit}` : ""
  const times = computeRuleRollupStats(rule).totalOccurrences
  const why = reasons.map(plainReason).join(", ")
  return (
    <li data-nested-alert-id={rule.id}>
      <div className={styles.alertHead}>
        <button type="button" disabled={!onOpenAlert} onClick={() => onOpenAlert?.(rule.id, app)}>{rule.name}</button>
        <Mark kind={STATE[rule.state].mark}>{STATE[rule.state].word}</Mark>
      </div>
      <p>
        {`Fires ${OPERATORS[rule.operator] ?? rule.operator} ${rule.threshold}${unit}`}
        {rule.lastValue === undefined ? "" : `, last read ${rule.lastValue}${unit}`}
        {times > 1 ? `, ${times} times` : ""}
      </p>
      <p className={styles.why}>
        {why.charAt(0).toUpperCase() + why.slice(1)}
        {rule.tags?.length ? `. Tagged ${rule.tags.slice(0, 5).join(", ")}` : ""}
      </p>
      <p className={styles.alertBoards}>
        {dashboards.map((target) => (
          <button
            key={target.dashboard.id}
            type="button"
            className={styles.link}
            title={opensWith(target, formatFocusWindowShort(node.focusWindow))}
            onClick={() => onOpenDashboard(target.dashboard.id, app, { window: node.focusWindow, service: rule.service ?? node.event.service ?? node.application?.name })}
          >
            {target.dashboard.title}{target.panelId ? `, panel ${target.panelId}` : ""}
          </button>
        ))}
        {isExplicit ? <GammaButton size="sm" variant="quiet" aria-label={`Unpin ${rule.name}`} onClick={onUnpin}>Unpin</GammaButton> : null}
      </p>
    </li>
  )
}
