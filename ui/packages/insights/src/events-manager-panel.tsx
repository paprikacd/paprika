"use client"

import { useMemo, useState } from "react"
import { X } from "lucide-react"
import type { AlertRule } from "./alerting"
import { formatApplicationRef, type ApplicationRef } from "./application-unification"
import { EventForm } from "./event-form"
import { EventIngest } from "./event-ingest"
import { EVENT_KINDS, EventShape, eventBegan, eventWhen, kindName } from "./event-parts"
import { GammaButton } from "./gamma/button"
import { formatFocusWindowShort, resolveEventTargets, type ResolvedEventContext } from "./incident-focus"
import { SearchField } from "./page/controls"
import { Facts, Section } from "./page/page"
import type { ObservationWindow } from "./time-window"
import { useWorkspaceOperations } from "./workspace-events-context"
import { filterStoredEvents, type StoredEvent, type StoredEventDraft } from "./workspace-events"
import "./lazy-style-boundary.css?events-manager-panel"
import styles from "./events-manager-panel.module.css"

const SOURCE_WORD: Record<StoredEvent["source"], string> = {
  manual: "by a person",
  alert: "by an alert",
  deploy: "by a deploy",
  system: "by the system",
  webhook: "through a webhook",
}
const STATE_WORD: Record<AlertRule["state"], string> = { firing: "firing", pending: "about to fire", silenced: "silenced", normal: "quiet" }
/** Links shown under one event; the Events page has them all. */
const LINKS_SHOWN = 4

export interface EventsManagerPanelProps {
  dashboardId: string
  dashboardTitle: string
  applications?: readonly ApplicationRef[]
  coveredApplications?: readonly ApplicationRef[]
  onOpenApplication?: (ref: ApplicationRef) => void
  onFocusTimeWindow?: (window: ObservationWindow) => void
  onClose: () => void
}

/** The events one dashboard's charts can show, beside that dashboard. */
export function EventsManagerPanel({
  dashboardId,
  dashboardTitle,
  applications = [],
  coveredApplications,
  onOpenApplication,
  onFocusTimeWindow,
  onClose,
}: EventsManagerPanelProps) {
  const {
    events,
    alertRules,
    dashboards,
    applications: ctxApplications,
    showChartEvents,
    setShowChartEvents,
    hiddenCategories,
    toggleCategoryFilter,
    saveEvent,
    deleteEvent,
    onOpenEventDashboard,
    onOpenAlert,
    onOpenApplication: ctxOpenApplication,
  } = useWorkspaceOperations()
  const openApplication = onOpenApplication ?? ctxOpenApplication
  const knownApplications = applications.length > 0 ? applications : ctxApplications

  const [openId, setOpenId] = useState<string | null>(null)
  const [search, setSearch] = useState("")
  const [adding, setAdding] = useState<"form" | "webhook" | null>(null)

  const shown = useMemo(
    () => filterStoredEvents(events, { dashboardId, coveredApplications, includeGlobal: true, search }),
    [events, dashboardId, coveredApplications, search],
  )

  async function record(draft: StoredEventDraft) {
    await saveEvent(draft)
    if (!showChartEvents) setShowChartEvents(true)
  }

  return (
    <section className={styles.panel} aria-label="Events and chart annotations">
      <header className={styles.header}>
        <h2>Events</h2>
        <GammaButton iconOnly size="sm" variant="quiet" aria-label="Close events panel" onClick={onClose}>
          <X size={16} aria-hidden="true" />
        </GammaButton>
        <p role="status">
          {showChartEvents
            ? `${shown.length === 1 ? "One event fits" : `${shown.length} events fit`} ${dashboardTitle}, and its charts draw the kinds that are ticked.`
            : `The charts leave events out now. ${shown.length === 1 ? "One fits" : `${shown.length} fit`} ${dashboardTitle}.`}
        </p>
      </header>

      <div className={styles.body}>
        <div className={styles.kinds} role="group" aria-label="Filter event categories on charts">
          {EVENT_KINDS.map((kind) => (
            <label key={kind.value}>
              <input
                type="checkbox"
                checked={!hiddenCategories.has(kind.value)}
                disabled={!showChartEvents}
                onChange={() => toggleCategoryFilter(kind.value)}
              />
              <EventShape kind={kind.value} />
              {kind.many}
            </label>
          ))}
        </div>
        <div className={styles.acts}>
          <GammaButton variant={adding === "form" ? "secondary" : "primary"} aria-expanded={adding === "form"} onClick={() => setAdding((now) => (now === "form" ? null : "form"))}>
            Record an event
          </GammaButton>
          <GammaButton aria-expanded={adding === "webhook"} onClick={() => setAdding((now) => (now === "webhook" ? null : "webhook"))}>
            Send events in
          </GammaButton>
          <GammaButton variant="quiet" onClick={() => setShowChartEvents(!showChartEvents)}>
            {showChartEvents ? "Hide from charts" : "Show on charts"}
          </GammaButton>
        </div>

        {adding === "form" ? (
          <Section title="Record an event">
            <EventForm
              here={{ id: dashboardId, title: dashboardTitle }}
              applications={applications}
              defaultApplication={coveredApplications?.[0]}
              defaultKind="deployment"
              onSave={async (draft) => {
                await record(draft)
                setAdding(null)
              }}
              onCancel={() => setAdding(null)}
            />
          </Section>
        ) : null}
        {adding === "webhook" ? <EventIngest dashboardId={dashboardId} onEvent={record} /> : null}

        <Section title="Newest first">
          <SearchField label="Search stored events" className={styles.search} placeholder="Title, service or tag" value={search} onChange={(event) => setSearch(event.target.value)} />
          {shown.length ? (
            <ul role="list" className={styles.list} aria-label="Stored workspace events">
              {shown.map((event) => {
                const open = event.id === openId
                return (
                  <li key={event.id} data-open={open || undefined}>
                    <button type="button" className={styles.row} aria-expanded={open} onClick={() => setOpenId(open ? null : event.id)}>
                      <EventShape kind={event.category} severity={event.severity} />
                      <span>
                        {event.title}
                        <small>
                          {[event.application ? formatApplicationRef(event.application) : event.service, SOURCE_WORD[event.source]].filter(Boolean).join(", ")}
                        </small>
                      </span>
                      <time dateTime={event.timestamp}>{eventBegan(event)}</time>
                    </button>
                    {open ? (
                      <PanelEvent
                        event={event}
                        resolved={resolveEventTargets(event, dashboards, alertRules, knownApplications)}
                        onFocusTimeWindow={onFocusTimeWindow}
                        onOpenDashboard={onOpenEventDashboard}
                        onOpenAlert={onOpenAlert}
                        onOpenApplication={openApplication}
                        onDelete={() => void deleteEvent(event.id)}
                      />
                    ) : null}
                  </li>
                )
              })}
            </ul>
          ) : (
            <p className={styles.none}>{search.trim() ? "No event fits these words." : "Nothing is recorded for this dashboard yet."}</p>
          )}
        </Section>
      </div>
    </section>
  )
}

function PanelEvent({
  event,
  resolved,
  onFocusTimeWindow,
  onOpenDashboard,
  onOpenAlert,
  onOpenApplication,
  onDelete,
}: {
  event: StoredEvent
  resolved: ResolvedEventContext
  onFocusTimeWindow?: (window: ObservationWindow) => void
  onOpenDashboard?: (event: StoredEvent, dashboardId?: string) => void
  onOpenAlert?: (alertId: string, app?: ApplicationRef) => void
  onOpenApplication?: (ref: ApplicationRef) => void
  onDelete: () => void
}) {
  const { application, focusWindow } = resolved
  const range = formatFocusWindowShort(focusWindow)
  return (
    <div className={styles.open}>
      {event.description ? <p>{event.description}</p> : null}
      <Facts
        items={[
          { label: "Kind", value: `${kindName(event.category)}, ${event.severity}` },
          { label: "When", value: eventWhen(event) },
          ...(application
            ? [{
                label: "For",
                value: onOpenApplication ? (
                  <button type="button" className={styles.link} onClick={() => onOpenApplication(application)}>{formatApplicationRef(application)}</button>
                ) : formatApplicationRef(application),
              }]
            : event.service ? [{ label: "For", value: event.service }] : []),
          { label: "Shown on", value: event.application ? "Dashboards of its application" : event.dashboardId ? "The dashboards it names" : "Every dashboard" },
          ...(event.author ? [{ label: "Recorded by", value: event.author }] : []),
          ...(event.tags.length ? [{ label: "Tags", value: event.tags.join(", ") }] : []),
          ...(onOpenDashboard && resolved.dashboards.length
            ? [{
                label: "See it on",
                value: (
                  <span className={styles.links}>
                    {resolved.dashboards.slice(0, LINKS_SHOWN).map((target) => (
                      <button
                        key={target.dashboard.id}
                        type="button"
                        className={styles.link}
                        title={[...Object.entries(target.variables).map(([name, value]) => `${name} ${value}`), range].filter(Boolean).join(", ")}
                        onClick={() => onOpenDashboard(event, target.dashboard.id)}
                      >
                        {target.dashboard.title}
                      </button>
                    ))}
                  </span>
                ),
              }]
            : []),
          ...(resolved.relatedAlerts.length
            ? [{
                label: "Alerts",
                value: (
                  <span className={styles.links}>
                    {resolved.relatedAlerts.slice(0, LINKS_SHOWN).map((rule) => (
                      <span key={rule.id}>
                        <button type="button" className={styles.link} disabled={!onOpenAlert} onClick={() => onOpenAlert?.(rule.id, rule.application ?? application)}>{rule.name}</button>
                        {`, ${STATE_WORD[rule.state]}, ${rule.operator} ${rule.threshold}${rule.unit ? ` ${rule.unit}` : ""}`}
                      </span>
                    ))}
                  </span>
                ),
              }]
            : []),
        ]}
      />
      <div className={styles.acts}>
        {onFocusTimeWindow && focusWindow ? (
          <GammaButton size="sm" aria-label={`Focus chart window on ${event.title}`} onClick={() => onFocusTimeWindow(focusWindow)}>
            {range ? `Show ${range} on the charts` : "Show that time on the charts"}
          </GammaButton>
        ) : null}
        <GammaButton size="sm" variant="quiet" aria-label={`Delete event ${event.title}`} onClick={onDelete}>Delete</GammaButton>
      </div>
    </div>
  )
}
