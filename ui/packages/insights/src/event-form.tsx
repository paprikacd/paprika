import { useState, type FormEvent } from "react"
import { GammaButton } from "./gamma/button"
import { GammaInput, GammaTextarea } from "./gamma/input"
import { GammaSelect } from "./gamma/select"
import { formatApplicationRef, parseApplicationRef, type ApplicationRef } from "./application-unification"
import { EVENT_KINDS, EventShape, FormField, toLocalDatetimeInput } from "./event-parts"
import { Seg } from "./page/controls"
import type { Dashboard } from "./schema"
import {
  EVENT_CATEGORY_META,
  getEventMappedDashboardIds,
  validateStoredEventDraft,
  type StoredEvent,
  type StoredEventDraft,
  type WorkspaceEventCategory,
  type WorkspaceEventSeverity,
} from "./workspace-events"
import "./lazy-style-boundary.css?event-parts"
import styles from "./event-parts.module.css"

type Scope = "global" | "app" | "dashboard"

const QUICK_TIMES = [
  { label: "2 minutes ago", start: 2 },
  { label: "15 minutes ago", start: 15 },
  { label: "30 to 18 minutes ago", start: 30, end: 18 },
]

/**
 * Records an event, or changes `event`. With `here` (a panel beside one dashboard) it asks how widely to show it;
 * without, it asks which of `dashboards` show it.
 */
export function EventForm({
  event,
  here,
  dashboards = [],
  applications,
  defaultApplication,
  defaultKind,
  onSave,
  onCancel,
}: {
  event?: StoredEvent
  here?: { id: string; title: string }
  dashboards?: readonly Dashboard[]
  applications: readonly ApplicationRef[]
  defaultApplication?: ApplicationRef
  defaultKind: WorkspaceEventCategory
  onSave: (draft: StoredEventDraft) => Promise<void>
  onCancel: () => void
}) {
  const firstApp = defaultApplication ?? applications[0]
  const [title, setTitle] = useState(event?.title ?? "")
  const [kind, setKind] = useState<WorkspaceEventCategory>(event?.category ?? defaultKind)
  const [severity, setSeverity] = useState<WorkspaceEventSeverity>(event?.severity ?? EVENT_CATEGORY_META[defaultKind].defaultSeverity)
  const [scope, setScope] = useState<Scope>("global")
  const [appKey, setAppKey] = useState(() => {
    if (event) return event.application ? formatApplicationRef(event.application) : ""
    return firstApp ? formatApplicationRef(firstApp) : ""
  })
  const [service, setService] = useState(event ? (event.service ?? "") : here ? "" : (firstApp?.name ?? ""))
  const [boards, setBoards] = useState<string[]>(() => (event ? getEventMappedDashboardIds(event) : dashboards[0] ? [dashboards[0].id] : []))
  const [allBoards, setAllBoards] = useState(false)
  const [lasted, setLasted] = useState(Boolean(event?.endTimestamp))
  const [start, setStart] = useState(() => toLocalDatetimeInput(event ? Date.parse(event.timestamp) : Date.now() - 10 * 60_000))
  const [end, setEnd] = useState(() =>
    toLocalDatetimeInput(event ? Date.parse(event.endTimestamp ?? event.timestamp) + (event.endTimestamp ? 0 : 8 * 60_000) : Date.now() - 3 * 60_000),
  )
  const [tags, setTags] = useState(event?.tags.join(", ") ?? "")
  const [description, setDescription] = useState(event?.description ?? "")
  const [error, setError] = useState("")
  const [saving, setSaving] = useState(false)
  const asksApp = !here || scope === "app"
  const listed = allBoards ? dashboards : dashboards.slice(0, 12)

  function at(from: number, to: number | undefined, now: number) {
    setStart(toLocalDatetimeInput(now - from * 60_000))
    setLasted(to !== undefined)
    if (to !== undefined) setEnd(toLocalDatetimeInput(now - to * 60_000))
  }

  async function submit(submitted: FormEvent) {
    submitted.preventDefault()
    const startMs = Date.parse(start)
    const endMs = lasted ? Date.parse(end) : NaN
    const application = asksApp && appKey ? parseApplicationRef(appKey) : undefined
    const draft: StoredEventDraft = {
      ...(event ? { id: event.id, author: event.author } : {}),
      title,
      category: kind,
      severity,
      timestamp: Number.isFinite(startMs) ? new Date(startMs).toISOString() : "",
      ...(Number.isFinite(endMs) ? { endTimestamp: new Date(endMs).toISOString() } : {}),
      ...(here
        ? { dashboardId: scope === "dashboard" ? here.id : undefined }
        : { dashboardId: boards[0], dashboardIds: boards, linkedAlertIds: event?.linkedAlertIds }),
      application,
      service: service.trim() || application?.name || undefined,
      tags: tags.split(",").map((tag) => tag.trim()).filter(Boolean),
      description: description.trim() || undefined,
      source: event?.source ?? "manual",
    }
    const invalid = validateStoredEventDraft(draft)
    setError(invalid ?? "")
    if (invalid) return
    setSaving(true)
    try {
      await onSave(draft)
    } catch (failure) {
      setError(failure instanceof Error && failure.message ? failure.message : "The event could not be saved. Nothing was recorded.")
      setSaving(false)
    }
  }

  return (
    <form className={styles.form} data-compact={here ? "" : undefined} onSubmit={(submitted) => void submit(submitted)}>
      <FormField label="What happened" wide>
        <GammaInput aria-label="Event title" placeholder="Payments canary rollout v4.13" value={title} onChange={(e) => setTitle(e.target.value)} required />
      </FormField>
      <FormField label="Kind">
        <GammaSelect
          aria-label="Event category"
          value={kind}
          options={EVENT_KINDS.map((option) => ({ value: option.value, label: option.one, icon: <EventShape kind={option.value} /> }))}
          onValueChange={(value) => {
            const next = value as WorkspaceEventCategory
            setKind(next)
            setSeverity(EVENT_CATEGORY_META[next].defaultSeverity)
          }}
        />
      </FormField>
      <FormField label="How bad">
        <Seg
          label="Event severity"
          value={severity}
          options={[{ value: "info", label: "Info" }, { value: "warning", label: "Warning" }, { value: "critical", label: "Critical" }]}
          onChange={setSeverity}
        />
      </FormField>
      {here ? (
        <FormField label="Show it on" wide>
          <Seg
            label="Event scope"
            value={scope}
            options={[
              { value: "global", label: "Every dashboard" },
              ...(applications.length ? [{ value: "app" as const, label: "One application" }] : []),
              { value: "dashboard", label: "This dashboard", title: here.title },
            ]}
            onChange={setScope}
          />
        </FormField>
      ) : null}
      {asksApp ? (
        <FormField label="Application">
          <GammaSelect
            aria-label="Event application"
            value={appKey}
            searchable={applications.length > 8}
            options={[
              ...(here ? [] : [{ value: "", label: "None, it is about everything" }]),
              ...applications.map((app) => ({ value: formatApplicationRef(app), label: formatApplicationRef(app) })),
            ]}
            onValueChange={(value) => {
              setAppKey(value)
              const app = parseApplicationRef(value)
              if (!here && app && !service) setService(app.name)
            }}
          />
        </FormField>
      ) : null}
      {here && scope === "app" ? null : (
        <FormField label="Service">
          <GammaInput aria-label="Event service" placeholder="payments" value={service} onChange={(e) => setService(e.target.value)} />
        </FormField>
      )}
      <FormField label="Began">
        <GammaInput type="datetime-local" aria-label="Event start time" value={start} onChange={(e) => setStart(e.target.value)} />
      </FormField>
      {lasted ? (
        <FormField label="Ended">
          <GammaInput type="datetime-local" aria-label="Event end time" value={end} onChange={(e) => setEnd(e.target.value)} />
        </FormField>
      ) : null}
      <div className={styles.times} data-wide="">
        <label className={styles.check}>
          <input type="checkbox" checked={lasted} onChange={(e) => setLasted(e.target.checked)} />
          It has an end, so shade the time between
        </label>
        {event ? null : (
          <span role="group" aria-label="Quick times" className={styles.quickTimes}>
            {QUICK_TIMES.map((quick) => (
              <GammaButton key={quick.label} size="sm" variant="quiet" onClick={() => at(quick.start, quick.end, Date.now())}>{quick.label}</GammaButton>
            ))}
          </span>
        )}
      </div>
      <FormField label="Tags, with commas between" wide={Boolean(here)}>
        <GammaInput aria-label="Event tags" placeholder="incident, payments, postgres" value={tags} onChange={(e) => setTags(e.target.value)} />
      </FormField>
      <FormField label="More about it" wide>
        <GammaTextarea
          aria-label={here ? "Event details" : "Event description"}
          placeholder="Release, symptoms, or what was done about it"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </FormField>
      {!here && dashboards.length ? (
        <fieldset className={styles.boards}>
          <legend>Draw it on the charts of {boards.length === 1 ? "one dashboard" : `${boards.length} dashboards`}</legend>
          <div>
            {listed.map((board) => (
              <label key={board.id} className={styles.check}>
                <input
                  type="checkbox"
                  checked={boards.includes(board.id)}
                  onChange={() => setBoards((ids) => (ids.includes(board.id) ? ids.filter((id) => id !== board.id) : [...ids, board.id]))}
                />
                <span>{board.title}</span>
              </label>
            ))}
          </div>
          {listed.length < dashboards.length ? (
            <GammaButton size="sm" variant="quiet" onClick={() => setAllBoards(true)}>{dashboards.length - listed.length} more dashboards</GammaButton>
          ) : null}
        </fieldset>
      ) : null}
      {error ? <p role="alert" className={styles.error}>{error}</p> : null}
      <div className={styles.formActs} data-wide="">
        <GammaButton variant="primary" type="submit" loading={saving}>{event ? "Save changes" : "Record it"}</GammaButton>
        <GammaButton variant="quiet" onClick={onCancel}>Cancel</GammaButton>
      </div>
    </form>
  )
}
