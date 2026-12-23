import type { ReactNode } from "react"
import type { WorkspaceEventCategory, WorkspaceEventSeverity } from "./workspace-events"
import "./lazy-style-boundary.css?event-parts"
import styles from "./event-parts.module.css"

export const EVENT_KINDS: { value: WorkspaceEventCategory; one: string; many: string }[] = [
  { value: "deployment", one: "Deploy", many: "Deploys" },
  { value: "release", one: "Release", many: "Releases" },
  { value: "incident", one: "Incident", many: "Incidents" },
  { value: "alert", one: "Alert", many: "Alerts" },
  { value: "maintenance", one: "Maintenance", many: "Maintenance" },
  { value: "annotation", one: "Note", many: "Notes" },
]
export const kindName = (kind: WorkspaceEventCategory) => EVENT_KINDS.find((entry) => entry.value === kind)?.one ?? kind

/** The kind as a shape and the severity as its colour. Always beside words, so it is hidden from readers. */
export function EventShape({ kind, severity = "info", large = false }: { kind: WorkspaceEventCategory; severity?: WorkspaceEventSeverity; large?: boolean }) {
  return <i aria-hidden="true" className={styles.shape} data-kind={kind} data-severity={severity} data-large={large || undefined} />
}

/** `datetime-local` wants the wall clock, without a zone. */
export function toLocalDatetimeInput(ms: number): string {
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

const DATE_TIME = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hour12: false })
const TIME = new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit", hour12: false })

/** "16 Dec, 07:33", and "to 07:45" for one that lasted. */
export function eventWhen(event: { timestamp: string; endTimestamp?: string }): string {
  const start = new Date(event.timestamp)
  if (Number.isNaN(start.getTime())) return "Time not known"
  const end = event.endTimestamp ? new Date(event.endTimestamp) : undefined
  if (!end || Number.isNaN(end.getTime())) return DATE_TIME.format(start)
  return `${DATE_TIME.format(start)} to ${(start.toDateString() === end.toDateString() ? TIME : DATE_TIME).format(end)}`
}

/** The clock alone for one from today, else the day too. */
export function eventBegan(event: { timestamp: string }): string {
  const start = new Date(event.timestamp)
  return start.toDateString() === new Date().toDateString() ? TIME.format(start) : eventWhen({ timestamp: event.timestamp })
}

/** A labelled control in a form; children is one control that carries its own accessible name. */
export function FormField({ label, wide = false, children }: { label: string; wide?: boolean; children: ReactNode }) {
  return (
    <div className={styles.field} data-wide={wide || undefined}>
      <span aria-hidden="true">{label}</span>
      {children}
    </div>
  )
}
