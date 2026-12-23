import type { EventCorrelationNode } from "./event-correlation"
import type { WorkspaceEventCategory, WorkspaceEventSeverity } from "./workspace-events"

/** Where the line stops at now, as a share of the drawing. The rest is room for the last labels. */
const NOW_AT = 0.8
/** Events stand clear of the line's start by this share. */
const LEAD = 0.03
const HOUR = 3_600_000
const DAY = 24 * HOUR
/** The most rows of labels above the line; an event past that keeps its mark and its place in the list. */
export const LABEL_ROWS = 6

export interface TimelineTick {
  /** Share of the drawing's width. */
  x: number
  big: string
  small?: string
  /** False for a day on which nothing is recorded. */
  used: boolean
}

export interface TimelineStop {
  id: string
  title: string
  time: string
  category: WorkspaceEventCategory
  severity: WorkspaceEventSeverity
  x: number
  /** End of an event that lasted, as a share. */
  endX?: number
  /** Row of the label, 0 nearest the line; undefined when it has no room. */
  row?: number
}

export interface EventTimeline {
  stops: TimelineStop[]
  ticks: TimelineTick[]
  nowX: number
}

/** About how wide a label is at 13px, without laying it out. */
function labelWidth(title: string, time: string, chosen: boolean): number {
  return title.length * (chosen ? 8.2 : 6.6) + time.length * 6.6 + 24
}

/**
 * Places events on one line at their real times: `width` is the drawing's width in pixels. A label sits to the right of
 * its stem, on a row above every stem it would cross.
 */
export function buildEventTimeline(
  nodes: readonly Pick<EventCorrelationNode, "event">[],
  { width, nowMs = Date.now(), chosenId, locale }: { width: number; nowMs?: number; chosenId?: string; locale?: string },
): EventTimeline {
  const events = nodes
    .map(({ event }) => ({ event, at: Date.parse(event.timestamp), end: event.endTimestamp ? Date.parse(event.endTimestamp) : NaN }))
    .filter(({ at }) => Number.isFinite(at))
    .sort((a, b) => a.at - b.at)
  if (!events.length) return { stops: [], ticks: [], nowX: NOW_AT }

  const last = Math.max(nowMs, ...events.map(({ at, end }) => (Number.isFinite(end) ? end : at)))
  const first = events[0].at
  const span = Math.max(10 * 60_000, last - first)
  const startMs = last - span / (1 - LEAD)
  const place = (ms: number) => ((ms - startMs) / (last - startMs)) * NOW_AT
  const short = last - startMs <= 1.5 * DAY
  const clock = new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit", hour12: false })
  const today = new Date(nowMs).toDateString()

  const stops: TimelineStop[] = events.map(({ event, at, end }) => ({
    id: event.id,
    title: event.title,
    time: short || new Date(at).toDateString() === today ? clock.format(at) : "",
    category: event.category,
    severity: event.severity,
    x: place(at),
    ...(Number.isFinite(end) && end > at ? { endX: place(end) } : {}),
  }))
  placeLabels(stops, width, chosenId)
  return {
    stops,
    ticks: short ? hourTicks(startMs, last, place, clock, width) : dayTicks(startMs, last, place, events.map(({ at }) => at), nowMs, width, locale),
    nowX: place(nowMs),
  }
}

function placeLabels(stops: TimelineStop[], width: number, chosenId?: string) {
  const placed: { x: number; row: number }[] = []
  // From the newest back: a label only ever crosses the stems to its right, which are already placed.
  for (let index = stops.length - 1; index >= 0; index -= 1) {
    const stop = stops[index]
    const x = stop.x * width
    const chosen = stop.id === chosenId
    const reach = x + labelWidth(stop.title, stop.time, chosen)
    const row = placed.reduce((lowest, other) => (other.x >= x && other.x < reach ? Math.max(lowest, other.row + 1) : lowest), 0)
    if (row >= LABEL_ROWS) {
      // The chosen one is always named, on a row no other label uses.
      if (chosen) stop.row = LABEL_ROWS
      continue
    }
    stop.row = row
    placed.push({ x, row })
  }
}

function hourTicks(startMs: number, endMs: number, place: (ms: number) => number, clock: Intl.DateTimeFormat, width: number): TimelineTick[] {
  const most = Math.max(2, Math.floor((width * NOW_AT) / 110))
  const step = [5, 10, 15, 30, 60, 120, 180, 360, 720].map((minutes) => minutes * 60_000).find((ms) => (endMs - startMs) / ms <= most) ?? DAY
  const day = new Date(startMs)
  day.setHours(0, 0, 0, 0)
  const ticks: TimelineTick[] = []
  for (let at = day.getTime(); at < endMs - step * 0.3; at += step) {
    if (at >= startMs) ticks.push({ x: place(at), big: clock.format(at), used: true })
  }
  return ticks
}

function dayTicks(
  startMs: number,
  endMs: number,
  place: (ms: number) => number,
  times: readonly number[],
  nowMs: number,
  width: number,
  locale?: string,
): TimelineTick[] {
  const days = (endMs - startMs) / DAY
  const every = Math.max(1, Math.ceil(days / Math.max(2, (width * NOW_AT) / 76)))
  const used = new Set(times.map((ms) => new Date(ms).toDateString()))
  const number = new Intl.DateTimeFormat(locale, { day: "numeric" })
  const name = new Intl.DateTimeFormat(locale, every > 1 || days > 21 ? { month: "short" } : { weekday: "short" })
  const today = new Date(nowMs).toDateString()
  const ticks: TimelineTick[] = []
  const day = new Date(startMs)
  day.setHours(0, 0, 0, 0)
  // setDate, not a fixed 24 hours: a day can be 23 or 25 of them.
  for (; day.getTime() <= endMs; day.setDate(day.getDate() + every)) {
    const key = day.toDateString()
    // The first day began before the line does; its number stands at the start.
    const x = Math.max(0, place(day.getTime()))
    const isToday = key === today
    if (ticks.length && (x - ticks[ticks.length - 1].x) * width < 48) {
      if (!isToday) continue
      ticks.pop()
    }
    ticks.push({ x, big: number.format(day), small: isToday ? `${name.format(day)}, today` : name.format(day), used: every > 1 || used.has(key) })
  }
  return ticks
}

/** One sentence on what is recorded, and on how much of it is shown. */
export function describeEvents(all: readonly EventCorrelationNode[], shown: number, { nowMs = Date.now(), locale }: { nowMs?: number; locale?: string } = {}): string {
  if (!all.length) return "Nothing is recorded yet."
  if (shown < all.length) return shown ? `${shown} of ${all.length} events ${shown === 1 ? "fits" : "fit"} what you asked for.` : `None of the ${all.length} events fits what you asked for.`
  const oldest = Math.min(...all.map(({ event }) => Date.parse(event.timestamp)).filter(Number.isFinite))
  const since = !Number.isFinite(oldest)
    ? ""
    : new Date(oldest).toDateString() === new Date(nowMs).toDateString()
      ? ` since ${new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit", hour12: false }).format(oldest)} today`
      : ` since ${new Intl.DateTimeFormat(locale, { day: "numeric", month: "long" }).format(oldest)}`
  const critical = all.filter(({ event }) => event.severity === "critical").length
  const alerted = all.filter(({ correlatedAlerts }) => correlatedAlerts.length).length
  const count = (n: number) => (n === 1 ? "one" : String(n))
  const firing = all.reduce((sum, node) => sum + node.firingAlertCount, 0)
  const parts = [
    critical ? `${count(critical)} ${critical === 1 ? "is" : "are"} critical` : "none is critical",
    alerted
      ? `${count(alerted)} ${alerted === 1 ? "has" : "have"} an alert that goes with ${alerted === 1 ? "it" : "them"}${firing ? ", some still firing" : ""}`
      : "no alert goes with any of them",
  ]
  const rest = parts.join(", and ")
  return `${all.length === 1 ? "One event" : `${all.length} events`}${since}. ${rest.charAt(0).toUpperCase()}${rest.slice(1)}.`
}

/** Why an alert stands beside an event, in plain words. */
export function plainReason(reason: string): string {
  if (reason === "Pinned link") return "you pinned it"
  if (reason === "Window match") return "about the same time"
  if (reason.startsWith("App ")) return "same application"
  if (reason.startsWith("Service ")) return "same service"
  if (reason.startsWith("Board ")) return `also on ${reason.slice(6)}`
  if (reason.startsWith("#")) return `tagged ${reason.replaceAll("#", "")}`
  return reason
}
