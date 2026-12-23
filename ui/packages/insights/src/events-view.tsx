"use client"

import { useMemo, useState } from "react"
import { formatApplicationRef, type ApplicationRef } from "./application-unification"
import { EventBoards } from "./event-boards"
import { buildEventCorrelationTree, toggleEventAlertLink, toggleEventDashboardMapping } from "./event-correlation"
import { EventForm } from "./event-form"
import { EventIngest } from "./event-ingest"
import { EVENT_KINDS, EventShape, eventBegan } from "./event-parts"
import { EventAlerts, EventStory } from "./event-story"
import { describeEvents } from "./event-timeline"
import { EventTimelineView } from "./event-timeline-view"
import { GammaButton } from "./gamma/button"
import { GammaSelect } from "./gamma/select"
import { SearchField, Seg } from "./page/controls"
import { CountedTabs, LineState, PageHead, Section } from "./page/page"
import type { Dashboard } from "./schema"
import type { ObservationWindow } from "./time-window"
import { useWorkspaceOperations } from "./workspace-events-context"
import type { StoredEvent, StoredEventDraft, WorkspaceEventCategory, WorkspaceEventSeverity } from "./workspace-events"
import "./lazy-style-boundary.css?events-view"
import styles from "./events-view.module.css"

/** Stops past this many crowd the line; the list still holds every event. */
const STOPS_SHOWN = 60
const ROWS_SHOWN = 14

type EventsTab = "chosen" | "mapping" | "webhook"
type OnlyFilter = "all" | "incidents" | "correlated" | "mapped"

export interface EventsViewProps {
  dashboards: readonly Dashboard[]
  applications?: readonly ApplicationRef[]
  onOpenApplication?: (ref: ApplicationRef) => void
  onOpenDashboard: (
    dashboardId: string,
    app?: ApplicationRef,
    options?: {
      window?: ObservationWindow
      extraVariables?: Record<string, string>
      service?: string
    },
  ) => void
  onOpenAlert?: (alertId: string, app?: ApplicationRef) => void
  onClose?: () => void
}

export function EventsView({
  dashboards,
  applications = [],
  onOpenApplication,
  onOpenDashboard,
  onOpenAlert,
  onClose,
}: EventsViewProps) {
  const { events, alertRules, showChartEvents, setShowChartEvents, saveEvent, deleteEvent } = useWorkspaceOperations()

  const [tab, setTab] = useState<EventsTab>("chosen")
  const [only, setOnly] = useState<OnlyFilter>("all")
  const [search, setSearch] = useState("")
  const [categoryFilter, setCategoryFilter] = useState<WorkspaceEventCategory | "all">("all")
  const [severityFilter, setSeverityFilter] = useState<WorkspaceEventSeverity | "all">("all")
  const [appFilter, setAppFilter] = useState("all")
  const [dashboardFilter, setDashboardFilter] = useState("all")
  const [tagFilter, setTagFilter] = useState<string | null>(null)
  const [filtersOpen, setFiltersOpen] = useState(false)
  const [pickedId, setPickedId] = useState<string | null>(null)
  const [mappingId, setMappingId] = useState<string>()
  const [allRows, setAllRows] = useState(false)
  /** "new", or the event being changed. */
  const [form, setForm] = useState<"new" | StoredEvent | null>(null)

  const nodes = useMemo(
    () => buildEventCorrelationTree(events, alertRules, dashboards, applications),
    [events, alertRules, dashboards, applications],
  )

  const tagCounts = useMemo(() => {
    const counts = new Map<string, number>()
    for (const { event } of nodes) {
      for (const tag of event.tags) {
        const key = tag.trim().toLowerCase()
        if (key) counts.set(key, (counts.get(key) ?? 0) + 1)
      }
    }
    return [...counts.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  }, [nodes])

  const filteredNodes = useMemo(() => {
    const q = search.trim().toLowerCase()
    return nodes.filter((node) => {
      if (
        only === "incidents" &&
        node.event.category !== "incident" &&
        node.event.severity !== "critical"
      ) {
        return false
      }
      if (only === "correlated" && node.correlatedAlerts.length === 0) {
        return false
      }
      if (only === "mapped" && node.mappedDashboardIds.length === 0) {
        return false
      }
      if (categoryFilter !== "all" && node.event.category !== categoryFilter) {
        return false
      }
      if (severityFilter !== "all" && node.event.severity !== severityFilter) {
        return false
      }
      if (appFilter !== "all") {
        const nodeApp = node.application ? formatApplicationRef(node.application) : ""
        if (nodeApp !== appFilter) return false
      }
      if (dashboardFilter !== "all") {
        const matchesDash =
          node.mappedDashboardIds.includes(dashboardFilter) ||
          node.dashboards.some((d) => d.dashboard.id === dashboardFilter) ||
          node.correlatedAlerts.some((a) =>
            a.dashboards.some((d) => d.dashboard.id === dashboardFilter),
          )
        if (!matchesDash) return false
      }
      if (tagFilter && !node.event.tags.some((t) => t.toLowerCase() === tagFilter)) {
        return false
      }
      if (q) {
        const hay = [
          node.event.title,
          node.event.description ?? "",
          node.event.service ?? "",
          node.application ? formatApplicationRef(node.application) : "",
          ...node.event.tags,
          ...node.correlatedAlerts.map((a) => a.rule.name),
          ...node.dashboards.map((d) => d.dashboard.title),
        ]
          .join(" ")
          .toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [nodes, only, categoryFilter, severityFilter, appFilter, dashboardFilter, tagFilter, search])

  const hiddenFilters = [only !== "all", appFilter !== "all", dashboardFilter !== "all", tagFilter !== null].filter(Boolean).length
  const filtered = hiddenFilters > 0 || categoryFilter !== "all" || severityFilter !== "all" || search.trim() !== ""
  const chosen =
    filteredNodes.find((node) => node.event.id === pickedId) ??
    filteredNodes.find((node) => node.event.severity === "critical") ??
    filteredNodes[0]
  const stops = filteredNodes.slice(0, STOPS_SHOWN)
  const rows = allRows ? filteredNodes : filteredNodes.slice(0, ROWS_SHOWN)

  function reset() {
    setOnly("all")
    setCategoryFilter("all")
    setSeverityFilter("all")
    setAppFilter("all")
    setDashboardFilter("all")
    setTagFilter(null)
    setSearch("")
  }

  function choose(id: string) {
    setPickedId(id)
    setTab("chosen")
    setForm(null)
  }

  async function record(draft: StoredEventDraft) {
    const saved = await saveEvent(draft)
    if (!showChartEvents) setShowChartEvents(true)
    setPickedId(saved.id)
  }

  const pickTag = (tag: string) => setTagFilter((current) => (current === tag ? null : tag))

  return (
    <div className={styles.page} data-events-dedicated-view="">
      <PageHead
        title="Events"
        say={
          <span role="status">
            {describeEvents(nodes, filteredNodes.length)}
            {stops.length < filteredNodes.length ? ` The line shows the newest ${stops.length}.` : ""}
          </span>
        }
        line={false}
        actions={
          <>
            {onClose ? <GammaButton variant="quiet" onClick={onClose}>Dashboards</GammaButton> : null}
            <GammaButton variant="quiet" title={showChartEvents ? "Charts draw these events now" : "Charts leave these events out now"} onClick={() => setShowChartEvents(!showChartEvents)}>
              {showChartEvents ? "Hide from charts" : "Show on charts"}
            </GammaButton>
            <GammaButton variant={form ? "secondary" : "primary"} onClick={() => setForm("new")}>Record an event</GammaButton>
          </>
        }
      />

      <div className={styles.filters}>
        <div className={styles.kinds} role="group" aria-label="Filter by kind">
          <button type="button" aria-pressed={categoryFilter === "all"} onClick={() => setCategoryFilter("all")}>
            Everything <span>{nodes.length}</span>
          </button>
          {EVENT_KINDS.map((kind) => {
            const count = nodes.filter((node) => node.event.category === kind.value).length
            return count || categoryFilter === kind.value ? (
              <button key={kind.value} type="button" aria-pressed={categoryFilter === kind.value} onClick={() => setCategoryFilter(kind.value)}>
                <EventShape kind={kind.value} />
                {kind.many} <span>{count}</span>
              </button>
            ) : null
          })}
        </div>
        <div className={styles.narrow}>
        <SearchField label="Filter events" placeholder="Event, alert or tag" value={search} onChange={(event) => setSearch(event.target.value)} />
        <Seg
          label="Filter by severity"
          value={severityFilter}
          options={[{ value: "all", label: "All" }, { value: "critical", label: "Critical" }, { value: "warning", label: "Warning" }, { value: "info", label: "Info" }]}
          onChange={setSeverityFilter}
        />
        <GammaButton aria-expanded={filtersOpen} onClick={() => setFiltersOpen((open) => !open)}>
          {hiddenFilters ? `More filters, ${hiddenFilters} on` : "More filters"}
        </GammaButton>
        </div>
      </div>
      {filtersOpen ? (
        <div className={styles.moreFilters}>
          <GammaSelect
            aria-label="Filter by application"
            value={appFilter}
            searchable={applications.length > 8}
            options={[{ value: "all", label: "Any application" }, ...applications.map((app) => ({ value: formatApplicationRef(app), label: formatApplicationRef(app) }))]}
            onValueChange={setAppFilter}
          />
          <GammaSelect
            aria-label="Filter by dashboard"
            value={dashboardFilter}
            searchable={dashboards.length > 8}
            options={[{ value: "all", label: "Any dashboard" }, ...dashboards.map((dashboard) => ({ value: dashboard.id, label: dashboard.title }))]}
            onValueChange={setDashboardFilter}
          />
          <GammaSelect
            aria-label="Only events that"
            value={only}
            options={[
              { value: "all", label: "Whatever they go with" },
              { value: "incidents", label: "Incidents, and anything critical" },
              { value: "correlated", label: "With an alert that goes with them" },
              { value: "mapped", label: "Drawn on a chosen dashboard" },
            ]}
            onValueChange={(value) => setOnly(value as OnlyFilter)}
          />
          {tagCounts.length ? (
            <GammaSelect
              aria-label="Filter by tag"
              value={tagFilter ?? ""}
              searchable={tagCounts.length > 8}
              options={[{ value: "", label: "Any tag" }, ...tagCounts.map(([tag, count]) => ({ value: tag, label: `${tag}, ${count}` }))]}
              onValueChange={(value) => setTagFilter(value || null)}
            />
          ) : null}
          {filtered ? <GammaButton variant="quiet" onClick={reset}>Clear all filters</GammaButton> : null}
        </div>
      ) : null}

      {stops.length ? (
        <EventTimelineView nodes={stops} chosenId={tab === "chosen" ? chosen?.event.id : undefined} onChoose={choose} />
      ) : (
        <LineState
          entry
          kind="empty"
          title={nodes.length ? "No event fits" : "Nothing is recorded yet"}
          className={styles.empty}
          actions={nodes.length ? <GammaButton onClick={reset}>Clear all filters</GammaButton> : undefined}
        >
          {nodes.length ? undefined : "Record a deploy, an incident or a note, or send events in, and every chart can show it."}
        </LineState>
      )}

      {form ? (
        <Section title={form === "new" ? "Record an event" : `Change ${form.title}`} className={styles.below}>
          <EventForm
            key={form === "new" ? "new" : form.id}
            event={form === "new" ? undefined : form}
            dashboards={dashboards}
            applications={applications}
            defaultKind="incident"
            onSave={async (draft) => {
              await record(draft)
              setForm(null)
              setTab("chosen")
            }}
            onCancel={() => setForm(null)}
          />
        </Section>
      ) : (
        <div className={styles.below}>
          <CountedTabs
            label="Events sections"
            value={tab}
            options={[
              { value: "chosen", label: "The one you chose" },
              { value: "mapping", label: "On dashboards", count: nodes.filter((node) => node.mappedDashboardIds.length).length },
              { value: "webhook", label: "Send events in" },
            ]}
            onChange={setTab}
          />
          {tab === "chosen" && chosen ? (
            <div className={styles.columns}>
              <EventStory
                key={`story-${chosen.event.id}`}
                node={chosen}
                dashboards={dashboards}
                tagFilter={tagFilter}
                onTag={pickTag}
                onToggleDashboard={(id) => void saveEvent(toggleEventDashboardMapping(chosen.event, id))}
                onEdit={() => setForm(chosen.event)}
                onDelete={() => void deleteEvent(chosen.event.id)}
                onOpenApplication={onOpenApplication}
                onOpenDashboard={onOpenDashboard}
              />
              <EventAlerts
                key={`alerts-${chosen.event.id}`}
                node={chosen}
                alertRules={alertRules}
                onTogglePin={(id) => void saveEvent(toggleEventAlertLink(chosen.event, id))}
                onOpenAlert={onOpenAlert}
                onOpenDashboard={onOpenDashboard}
              />
              <Section title="Newest first">
                <ul role="list" className={styles.rows} aria-label="Events, newest first">
                  {rows.map(({ event, firingAlertCount }) => (
                    <li key={event.id}>
                      <button type="button" className={styles.row} aria-pressed={event.id === chosen.event.id} onClick={() => choose(event.id)}>
                        <EventShape kind={event.category} severity={event.severity} />
                        <span>
                          {event.title}
                          {firingAlertCount ? <small>{firingAlertCount === 1 ? "An alert with it is firing" : `${firingAlertCount} alerts with it are firing`}</small> : null}
                        </span>
                        <time dateTime={event.timestamp}>{eventBegan(event)}</time>
                      </button>
                    </li>
                  ))}
                </ul>
                {rows.length < filteredNodes.length ? (
                  <GammaButton size="sm" variant="quiet" className={styles.moreRows} onClick={() => setAllRows(true)}>{filteredNodes.length - rows.length} older</GammaButton>
                ) : null}
              </Section>
            </div>
          ) : null}
          {tab === "mapping" ? (
            <EventBoards
              nodes={nodes}
              dashboards={dashboards}
              selectedId={mappingId}
              onSelect={setMappingId}
              onToggle={(event, id) => void saveEvent(toggleEventDashboardMapping(event, id))}
              onOpenDashboard={onOpenDashboard}
            />
          ) : null}
          {tab === "webhook" ? <EventIngest dashboardId={dashboards[0]?.id ?? "service-overview"} onEvent={record} /> : null}
        </div>
      )}
    </div>
  )
}
