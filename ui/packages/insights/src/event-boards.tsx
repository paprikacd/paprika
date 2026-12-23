import type { ApplicationRef } from "./application-unification"
import type { EventCorrelationNode } from "./event-correlation"
import { EventShape, eventWhen } from "./event-parts"
import { GammaButton } from "./gamma/button"
import type { Dashboard } from "./schema"
import type { StoredEvent } from "./workspace-events"
import type { ObservationWindow } from "./time-window"
import "./lazy-style-boundary.css?event-parts"
import parts from "./event-parts.module.css"
import "./lazy-style-boundary.css?events-view"
import styles from "./events-view.module.css"

/** Which events each dashboard draws on its charts, one dashboard at a time. */
export function EventBoards({
  nodes,
  dashboards,
  selectedId,
  onSelect,
  onToggle,
  onOpenDashboard,
}: {
  nodes: readonly EventCorrelationNode[]
  dashboards: readonly Dashboard[]
  selectedId?: string
  onSelect: (dashboardId: string) => void
  onToggle: (event: StoredEvent, dashboardId: string) => void
  onOpenDashboard: (dashboardId: string, app?: ApplicationRef, options?: { window?: ObservationWindow; service?: string }) => void
}) {
  const selected = dashboards.find((dashboard) => dashboard.id === selectedId) ?? dashboards[0]
  if (!selected) return <p className={styles.none}>There is no dashboard yet to draw events on.</p>
  const drawnOn = (id: string) => nodes.filter((node) => node.mappedDashboardIds.includes(id)).length
  const count = drawnOn(selected.id)
  return (
    <div className={styles.mapping} data-events-dashboard-mapping="">
      <ul role="list" className={styles.rows} aria-label="Dashboards">
        {dashboards.map((dashboard) => (
          <li key={dashboard.id}>
            <button type="button" className={styles.row} aria-pressed={dashboard.id === selected.id} onClick={() => onSelect(dashboard.id)}>
              <span>{dashboard.title}</span>
              <span>{drawnOn(dashboard.id)}</span>
            </button>
          </li>
        ))}
      </ul>
      <div>
        <div className={styles.mappingHead}>
          <p>
            Tick an event to draw it on the charts of <b>{selected.title}</b>. {count === 0 ? "They show none now." : count === 1 ? "They show one now." : `They show ${count} now.`}
          </p>
          <GammaButton size="sm" onClick={() => onOpenDashboard(selected.id)}>Open the dashboard</GammaButton>
        </div>
        <ul role="list" className={styles.mapped}>
          {nodes.map((node) => {
            const mapped = node.mappedDashboardIds.includes(selected.id)
            const through = !mapped && node.dashboards.some((target) => target.dashboard.id === selected.id)
            return (
              <li key={node.event.id}>
                <label className={parts.check}>
                  <input type="checkbox" checked={mapped} onChange={() => onToggle(node.event, selected.id)} />
                  <EventShape kind={node.event.category} severity={node.event.severity} />
                  <span>{node.event.title}</span>
                </label>
                <span>
                  {[
                    through ? "through its application" : undefined,
                    node.correlatedAlerts.length ? `${node.correlatedAlerts.length} ${node.correlatedAlerts.length === 1 ? "alert" : "alerts"}` : undefined,
                  ].filter(Boolean).join(", ")}
                </span>
                <span>{eventWhen(node.event)}</span>
                <button
                  type="button"
                  className={styles.link}
                  aria-label={`Go to the time of ${node.event.title}`}
                  onClick={() => onOpenDashboard(selected.id, node.application, { window: node.focusWindow, service: node.event.service ?? node.application?.name })}
                >
                  Go to that time
                </button>
              </li>
            )
          })}
        </ul>
      </div>
    </div>
  )
}
