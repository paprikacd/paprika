import { MoveRight } from "lucide-react"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { RevisionSource, type DashboardRevision, type DashboardRevisionList } from "./gen/paprika/insights/v1/revisions_pb"
import { InsightsHTTPError, type InsightsClient } from "./client"
import { GammaButton } from "./gamma/button"
import { CountedTabs, LineState, PageHead, useLineEntry } from "./page/page"
import {
  diffRevisions,
  missingRevisionProviders,
  referencedRevisionSavedQueries,
  summarizeRevisionDefinition,
  type RevisionChangeCategory,
  type RevisionDefinitionSummary,
  type SemanticRevisionChange,
} from "./revision-diff"
import type { Dashboard, Provider, SavedQueryEntry } from "./schema"
import "./lazy-style-boundary.css?dashboard-history"
import styles from "./dashboard-history.module.css"

export type HistoryClient = Pick<InsightsClient, "listRevisions" | "getRevision" | "restoreRevision">

export interface DashboardHistoryProps {
  /** The saved dashboard on the canvas. Previews are compared with it by default. */
  dashboard: Dashboard
  client: HistoryClient
  /** False while the canvas holds edits that a direct restore would replace, or a save is running. */
  canRestore: boolean
  /** Changes when the saved document changes, so the list is read again. */
  refreshKey: string
  /** The canvas now shows the restored document, with its ETag. */
  onRestored: (dashboard: Dashboard, etag: string | undefined) => void
  /** Loads the selected revision into the workspace draft for review and conditional save. */
  onRestoreDraft?: (dashboard: Dashboard, revisionNumber: number) => void
  /** Focuses an affected widget on the canvas when selected in the semantic change ledger. */
  onFocusWidget?: (widgetId: string) => void
  /** Workspace providers used to flag missing data sources in historical revisions. */
  providers?: readonly Pick<Provider, "id" | "name">[]
  onClose: () => void
  /** The workspace's saved queries, so drifted queries are named rather than shown by ID. */
  savedQueries?: readonly Pick<SavedQueryEntry, "id" | "name">[]
}

interface Preview {
  number: number
  status: "loading" | "ready" | "error"
  dashboard?: Dashboard
  etag?: string
}

/** How a restore would change the canvas: widgets by ID, plus the title. Only the selected revision is read. */
export interface RevisionChanges {
  titleFrom?: string
  titleTo?: string
  added: string[]
  removed: string[]
  changed: string[]
}

export function revisionChanges(current: Dashboard, revision: Dashboard): RevisionChanges {
  const now = new Map(current.widgets.map(widget => [widget.id, JSON.stringify(widget)]))
  const then = new Map(revision.widgets.map(widget => [widget.id, JSON.stringify(widget)]))
  const titleChanged = current.title !== revision.title
  return {
    ...(titleChanged ? { titleFrom: current.title, titleTo: revision.title } : {}),
    added: revision.widgets.filter(widget => !now.has(widget.id)).map(widget => widget.title),
    removed: current.widgets.filter(widget => !then.has(widget.id)).map(widget => widget.title),
    changed: revision.widgets.filter(widget => now.has(widget.id) && now.get(widget.id) !== then.get(widget.id)).map(widget => widget.title),
  }
}

const sourceLabel = (revision: DashboardRevision) => {
  switch (revision.source) {
    case RevisionSource.UI: return "Saved in Insights"
    case RevisionSource.MCP: return "Saved through MCP"
    case RevisionSource.CLI: return "CLI"
    case RevisionSource.TERRAFORM: return "Terraform"
    case RevisionSource.RESTORE: return `Restored from revision ${revision.restoredFrom}`
    case RevisionSource.BASELINE: return "Earliest saved version"
    default: return "Saved"
  }
}

const authorLabel = (revision: DashboardRevision) =>
  revision.author?.name || revision.author?.subject || (revision.source === RevisionSource.BASELINE ? "Unknown" : "Unknown author")

const whenLabel = (revision: DashboardRevision) => {
  const at = new Date(Number(revision.createdAtUnixMs))
  return Number.isNaN(at.getTime()) ? "Unknown time" : at.toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })
}

// What a failed restore means to the user. A read-only account reads the history but is refused the write; the proxy
// sends no permission signal, so the refusal is the first place the panel learns it.
function restoreFailure(error: unknown, number: number) {
  if (error instanceof InsightsHTTPError && error.status === 403)
    return "Your account can view this dashboard but not change it, so nothing was restored. Ask an administrator for Insights write access."
  if (error instanceof InsightsHTTPError && error.status === 404)
    return `Revision ${number} is no longer kept, so nothing was restored. The history is reloaded.`
  return error instanceof Error ? error.message : "Could not restore this revision."
}

// A dashboard that was never saved has no history yet; the server answers 404 for it.
function listFailure(error: unknown) {
  if (error instanceof InsightsHTTPError && error.status === 404) return "This dashboard has not been saved yet. Its history starts with the first save."
  return error instanceof Error ? error.message : "Could not load the history."
}

/** The saved queries a restore left as they are now, named where the workspace knows them. */
function driftSentence(revision: DashboardRevision, names: ReadonlyMap<string, string>) {
  const drifted = revision.driftedSavedQueries
  if (revision.source !== RevisionSource.RESTORE || drifted.length === 0) return ""
  const listed = drifted.map(pin => names.get(pin.id) ?? pin.id).join(", ")
  const noun = drifted.length === 1 ? "saved query" : "saved queries"
  return `Saved queries are not restored. ${drifted.length} ${noun} changed since revision ${revision.restoredFrom}: ${listed}.`
}

const dayLabel = (revision: DashboardRevision) => {
  const at = new Date(Number(revision.createdAtUnixMs))
  return Number.isNaN(at.getTime()) ? "No date" : at.toLocaleDateString(undefined, { day: "numeric", month: "short" })
}

const charts = (count: number) => `${count} ${count === 1 ? "chart" : "charts"}`

function changeSentence(changes: RevisionChanges) {
  const parts = [
    changes.added.length && `add ${charts(changes.added.length)}`,
    changes.removed.length && `remove ${changes.removed.length}`,
    changes.changed.length && `change ${changes.changed.length}`,
  ].filter(Boolean)
  return parts.length ? `Restoring would ${parts.join(", ")}.` : "This matches the dashboard as it is now."
}

/** A change to a chart as a whole, not to one of its fields. */
const WHOLE_CHART = /^widgets\[id=[^\]]+\]$/

type Mark = "new" | "changed" | "gone"

/**
 * Where the charts stand on the later of two versions, with what is new and what changed marked. Charts that are gone
 * are listed under it: their place may be another chart's now.
 */
function LayoutMap({ before, after, entries, highlighted }: {
  before: RevisionDefinitionSummary
  after: RevisionDefinitionSummary
  entries: readonly SemanticRevisionChange[]
  highlighted?: string
}) {
  const had = new Set(before.widgets.map((widget) => widget.id))
  const has = new Set(after.widgets.map((widget) => widget.id))
  const gone = before.widgets.filter((widget) => !has.has(widget.id))
  const domains = new Map<string, string[]>()
  for (const entry of entries) {
    if (!entry.widgetId) continue
    const known = domains.get(entry.widgetId) ?? []
    if (!known.includes(entry.domain)) domains.set(entry.widgetId, [...known, entry.domain])
  }
  const rows = Math.max(1, ...after.widgets.map((widget) => widget.layout.y + widget.layout.h))
  const tile = (widget: RevisionDefinitionSummary["widgets"][number], mark?: Mark) => (
    <>
      <span>{widget.title}</span>
      {mark && <small>{mark === "new" ? "New" : mark === "gone" ? "Gone" : domains.get(widget.id)?.join(", ")}</small>}
    </>
  )
  return (
    <>
      {after.widgets.length ? (
        <ul className={styles.map} aria-label="Layout" style={{ height: `clamp(200px, ${rows * 22}px, 620px)` }}>
          {after.widgets.map((widget) => {
            const mark = !had.has(widget.id) ? "new" : domains.has(widget.id) ? "changed" : undefined
            return (
              <li
                key={widget.id}
                title={`${widget.title} (${widget.type})`}
                data-mark={mark}
                data-highlighted={highlighted === widget.id || undefined}
                style={{
                  left: `${(widget.layout.x / 12) * 100}%`, width: `${(widget.layout.w / 12) * 100}%`,
                  top: `${(widget.layout.y / rows) * 100}%`, height: `${(widget.layout.h / rows) * 100}%`,
                }}
              >
                <div>{tile(widget, mark)}</div>
              </li>
            )
          })}
        </ul>
      ) : <p className={styles.quiet}>No charts in this version.</p>}
      {gone.length > 0 && (
        <ul className={styles.gone} aria-label="Gone from the layout">
          {gone.map((widget) => <li key={widget.id} data-highlighted={highlighted === widget.id || undefined}>{tile(widget, "gone")}</li>)}
        </ul>
      )}
    </>
  )
}

/** What the two definitions say about themselves, side by side. */
function Definitions({ before, after, beforeLabel, afterLabel }: {
  before: RevisionDefinitionSummary
  after: RevisionDefinitionSummary
  beforeLabel: string
  afterLabel: string
}) {
  const rows: [string, (summary: RevisionDefinitionSummary) => string | number][] = [
    ["Name", (summary) => summary.title],
    ["Time window", (summary) => summary.timeRangeLabel],
    ["Refresh", (summary) => summary.refreshLabel],
    ["Charts", (summary) => summary.widgetCount],
    ["Variables", (summary) => summary.variableCount],
    ["Data sources", (summary) => summary.providerIds.join(", ") || "None"],
  ]
  return (
    <table className={styles.definitions} aria-label="Definition">
      <thead><tr><th scope="col"><span className={styles.hidden}>Setting</span></th><th scope="col">{beforeLabel}</th><th scope="col">{afterLabel}</th></tr></thead>
      <tbody>
        {rows.map(([label, read]) => (
          <tr key={label} data-changed={read(before) !== read(after) || undefined}><th scope="row">{label}</th><td>{read(before)}</td><td>{read(after)}</td></tr>
        ))}
      </tbody>
    </table>
  )
}

/**
 * The open dashboard's versions, each a stop on the line. Pressing one compares it with the canvas, or with another
 * version, and says what changed in the data and in the looks. It can be brought back as a draft to review, or at once,
 * guarded by the ETag its list was read with.
 */
export function DashboardHistory({
  dashboard,
  client,
  canRestore,
  refreshKey,
  onRestored,
  onRestoreDraft,
  onFocusWidget,
  providers,
  onClose,
  savedQueries,
}: DashboardHistoryProps) {
  const [list, setList] = useState<DashboardRevisionList>()
  const [loadError, setLoadError] = useState<string>()
  const [loaded, setLoaded] = useState(false)
  const [preview, setPreview] = useState<Preview>()
  const [compareTarget, setCompareTarget] = useState<"current" | number>("current")
  const [compareDoc, setCompareDoc] = useState<Preview>()
  const [categoryFilter, setCategoryFilter] = useState<"All" | RevisionChangeCategory>("All")
  const [selectedChangeId, setSelectedChangeId] = useState<string>()
  const [looking, setLooking] = useState<"layout" | "definition">("layout")
  const [confirming, setConfirming] = useState(false)
  const [restoring, setRestoring] = useState(false)
  const [notice, setNotice] = useState("")
  const [restoreError, setRestoreError] = useState("")
  // The revision the last restore created. Its drifted saved queries are read from the reloaded list.
  const [restoredHead, setRestoredHead] = useState<number>()
  const cancelRef = useRef<HTMLButtonElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const headingRef = useRef<HTMLHeadingElement>(null)
  // Where focus goes once the confirm step closes: back to its trigger on cancel, or to the panel heading when a restore
  // ends, because the preview that held focus is gone.
  const focusAfterConfirm = useRef<"trigger" | "heading">(undefined)
  const listRequest = useRef<AbortController>(undefined)
  const previewRequest = useRef<AbortController>(undefined)
  const compareRequest = useRef<AbortController>(undefined)
  const dashboardId = dashboard.id
  const { listRevisions } = client

  const loadList = useCallback(async () => {
    listRequest.current?.abort()
    if (!listRevisions) return
    const controller = new AbortController()
    listRequest.current = controller
    try {
      const next = await listRevisions(dashboardId, controller.signal)
      if (controller.signal.aborted) return
      setList(next)
      setLoadError(undefined)
    } catch (error) {
      if (controller.signal.aborted) return
      setLoadError(listFailure(error))
    } finally {
      if (!controller.signal.aborted) setLoaded(true)
    }
  }, [listRevisions, dashboardId])

  const unavailable = !listRevisions
  // The list is read when the panel opens and again when the saved document changes. A stale list is never restored from:
  // the ETag it carries is only used for the restore it was read for.
  useEffect(() => {
    if (!listRevisions) return
    const controller = new AbortController()
    listRequest.current?.abort()
    listRequest.current = controller
    listRevisions(dashboardId, controller.signal).then(next => {
      if (controller.signal.aborted) return
      setList(next)
      setLoadError(undefined)
    }, (error: unknown) => {
      if (controller.signal.aborted) return
      setLoadError(listFailure(error))
    }).finally(() => {
      if (!controller.signal.aborted) setLoaded(true)
    })
    return () => controller.abort()
  }, [listRevisions, dashboardId, refreshKey])

  useEffect(() => {
    if (confirming) {
      cancelRef.current?.focus()
      return
    }
    const target = focusAfterConfirm.current
    focusAfterConfirm.current = undefined
    if (target === "trigger") triggerRef.current?.focus()
    else if (target === "heading") headingRef.current?.focus()
  }, [confirming])

  function cancelConfirm() {
    focusAfterConfirm.current = "trigger"
    setConfirming(false)
  }

  useEffect(() => () => {
    previewRequest.current?.abort()
    compareRequest.current?.abort()
  }, [])

  async function select(revision: DashboardRevision) {
    const number = revision.number
    setConfirming(false)
    setRestoreError("")
    setNotice("")
    setRestoredHead(undefined)
    setCompareTarget("current")
    setCompareDoc(undefined)
    setCategoryFilter("All")
    setSelectedChangeId(undefined)
    compareRequest.current?.abort()
    if (!client.getRevision) return
    previewRequest.current?.abort()
    const controller = new AbortController()
    previewRequest.current = controller
    setPreview({ number, status: "loading" })
    try {
      const { dashboard: stored, etag } = await client.getRevision(dashboardId, number, controller.signal)
      if (controller.signal.aborted) return
      setPreview({ number, status: "ready", dashboard: stored, etag })
    } catch (error) {
      if (controller.signal.aborted) return
      setPreview({ number, status: "error" })
      setRestoreError(error instanceof Error ? error.message : "Could not open this revision.")
    }
  }

  async function selectCompareTarget(value: string) {
    setSelectedChangeId(undefined)
    compareRequest.current?.abort()
    if (value === "current") {
      setCompareTarget("current")
      setCompareDoc(undefined)
      return
    }
    const number = Number(value)
    if (!Number.isInteger(number) || number <= 0 || !client.getRevision) return
    setCompareTarget(number)
    const controller = new AbortController()
    compareRequest.current = controller
    setCompareDoc({ number, status: "loading" })
    try {
      const { dashboard: stored, etag } = await client.getRevision(dashboardId, number, controller.signal)
      if (controller.signal.aborted) return
      setCompareDoc({ number, status: "ready", dashboard: stored, etag })
    } catch {
      if (controller.signal.aborted) return
      setCompareDoc({ number, status: "error" })
    }
  }

  // The page opens on what the last save changed. It is chosen once: after a restore or a conflict nothing is.
  const opened = useRef(false)
  useEffect(() => {
    if (!list || opened.current) return
    opened.current = true
    const before = list.revisions.find((revision) => revision.etag !== list.currentEtag)
    if (before) queueMicrotask(() => void select(before))
  })
  // The newest versions are the ones looked for first, so a line too long for the page starts at its end.
  const stops = useRef<HTMLOListElement>(null)
  const listed = list?.revisions.length
  useEffect(() => {
    if (stops.current && listed) stops.current.scrollLeft = stops.current.scrollWidth
  }, [listed])

  const reloadAfterConflict = async () => {
    focusAfterConfirm.current = "heading"
    setConfirming(false)
    setPreview(undefined)
    setCompareDoc(undefined)
    await loadList()
  }

  async function restore(number: number) {
    // The confirm step can stay open while the canvas gains edits; a restore then would replace them.
    if (!client.restoreRevision || !list || !canRestore) return
    setRestoring(true)
    setRestoreError("")
    setNotice("")
    setRestoredHead(undefined)
    try {
      const result = await client.restoreRevision(dashboardId, number, list.currentEtag)
      focusAfterConfirm.current = "heading"
      setConfirming(false)
      setPreview(undefined)
      setCompareDoc(undefined)
      onRestored(result.dashboard, result.etag)
      setNotice(result.revision ? `Restored revision ${number} as revision ${result.revision}.` : `Restored revision ${number}.`)
      setRestoredHead(result.revision || undefined)
      await loadList()
    } catch (error) {
      if (error instanceof InsightsHTTPError && (error.status === 409 || error.status === 412)) {
        await reloadAfterConflict()
        setRestoreError("This dashboard changed on the server, so nothing was restored. The history is reloaded. Check it and restore again.")
      } else if (error instanceof InsightsHTTPError && error.status === 404) {
        await reloadAfterConflict()
        setRestoreError(restoreFailure(error, number))
      } else {
        setRestoreError(restoreFailure(error, number))
      }
    } finally {
      setRestoring(false)
    }
  }

  const revisions = list?.revisions ?? []
  const queryNames = useMemo(() => new Map((savedQueries ?? []).map(query => [query.id, query.name])), [savedQueries])
  const canvasWidgetIds = useMemo(() => new Set(dashboard.widgets.map(widget => widget.id)), [dashboard.widgets])
  const restoredRevision = restoredHead ? revisions.find(revision => revision.number === restoredHead) : undefined
  const restoredDrift = restoredRevision ? driftSentence(restoredRevision, queryNames) : ""
  const selectedRevision = preview ? revisions.find(revision => revision.number === preview.number) : undefined
  const isCurrent = !!selectedRevision && selectedRevision.etag === list?.currentEtag
  const changes = preview?.status === "ready" && preview.dashboard ? revisionChanges(dashboard, preview.dashboard) : undefined
  const changeCount = changes ? changes.added.length + changes.removed.length + changes.changed.length + (changes.titleTo !== undefined ? 1 : 0) : 0

  const baseDashboard = compareTarget === "current"
    ? dashboard
    : (compareDoc?.status === "ready" ? compareDoc.dashboard : undefined)

  const semanticDiff = useMemo(() => {
    if (!baseDashboard || preview?.status !== "ready" || !preview.dashboard) return undefined
    // Always from the older to the newer, as the line runs. The canvas is newer than any version.
    return typeof compareTarget === "number" && compareTarget < preview.number
      ? diffRevisions(baseDashboard, preview.dashboard)
      : diffRevisions(preview.dashboard, baseDashboard)
  }, [baseDashboard, compareTarget, preview])

  const filteredEntries = useMemo(() => {
    if (!semanticDiff) return []
    if (categoryFilter === "All") return semanticDiff.entries
    return semanticDiff.entries.filter(entry => entry.category === categoryFilter)
  }, [semanticDiff, categoryFilter])

  const missingProvidersList = useMemo(() => {
    if (!providers || preview?.status !== "ready" || !preview.dashboard) return []
    return missingRevisionProviders(preview.dashboard, providers)
  }, [providers, preview])

  const referencedQueries = useMemo(() => {
    if (preview?.status !== "ready" || !preview.dashboard) return []
    return referencedRevisionSavedQueries(preview.dashboard)
  }, [preview])

  const baseSummary = useMemo(() => baseDashboard ? summarizeRevisionDefinition(baseDashboard) : undefined, [baseDashboard])
  const targetSummary = useMemo(() => preview?.status === "ready" && preview.dashboard ? summarizeRevisionDefinition(preview.dashboard) : undefined, [preview])
  const selectedEntry = filteredEntries.find(entry => entry.id === selectedChangeId)

  const inOrder = [...revisions].reverse()
  const flipped = !!preview && typeof compareTarget === "number" && compareTarget < preview.number
  const head = revisions.find((revision) => revision.etag === list?.currentEtag)
  const compared = compareTarget === "current" ? undefined : revisions.find((revision) => revision.number === compareTarget)
  // The two ends of what is compared, by number. The canvas stands at the version it was saved as.
  const ends = preview ? [preview.number, compareTarget === "current" ? head?.number ?? preview.number : compareTarget].sort((a, b) => a - b) : undefined
  const next = preview ? inOrder.find((revision) => revision.number > preview.number) : undefined

  const about = (revision: DashboardRevision) => (
    <div>
      <p className={styles.sideName}>{revision.message || sourceLabel(revision)}</p>
      <p className={styles.quiet}>
        {[`Revision ${revision.number}`, whenLabel(revision), authorLabel(revision), revision.message ? sourceLabel(revision) : "", charts(revision.widgetCount), revision.etag === list?.currentEtag ? "in use" : ""].filter(Boolean).join(", ")}
      </p>
      {driftSentence(revision, queryNames) && <p className={styles.quiet}>{driftSentence(revision, queryNames)}</p>}
    </div>
  )
  const aboutCanvas = canRestore && head ? about(head) : (
    <div>
      <p className={styles.sideName}>The dashboard now</p>
      <p className={styles.quiet}>With edits that are not saved, {charts(dashboard.widgets.length)}</p>
    </div>
  )
  const picked = selectedRevision ? about(selectedRevision) : null
  const other = compared ? about(compared) : aboutCanvas
  const pickedLabel = preview ? `Revision ${preview.number}` : ""
  const otherLabel = compareTarget === "current" ? "Now" : `Revision ${compareTarget}`
  const before = flipped ? baseSummary : targetSummary
  const after = flipped ? targetSummary : baseSummary
  const restorable = !!preview && !!selectedRevision && !isCurrent && preview.status === "ready" && !!preview.dashboard && !confirming
  const filters = [
    { value: "All" as const, label: "All", count: semanticDiff?.totalChanges },
    { value: "Data" as const, label: "Data", count: semanticDiff?.dataChanges },
    { value: "Appearance" as const, label: "Looks", count: semanticDiff?.appearanceChanges },
  ]
  const notThere = unavailable ? "Revision history is not available on this server." : loaded ? loadError : undefined

  return (
    <section aria-labelledby="dashboard-history-title" data-testid="dashboard-history">
      <PageHead
        line={false}
        title={<>{dashboard.title} <span className={styles.word}>history</span></>}
        titleProps={{ id: "dashboard-history-title", ref: headingRef, tabIndex: -1 }}
        say={revisions.length > 0
          ? `${revisions.length} saved ${revisions.length === 1 ? "version" : "versions"}. ${revisions.length > 1 ? "Press one to see what changed since." : "The next save adds another."}${list?.retentionLimit ? ` The newest ${list.retentionLimit} are kept.` : ""}`
          : undefined}
        actions={
          <>
            <GammaButton size="sm" variant="quiet" onClick={onClose}>Open the dashboard</GammaButton>
            {restorable && onRestoreDraft && (
              <GammaButton size="sm" variant="secondary" disabled={restoring} onClick={() => onRestoreDraft(preview.dashboard!, preview.number)}>
                Restore r{preview.number} as draft
              </GammaButton>
            )}
            {restorable && (
              <GammaButton
                ref={triggerRef}
                size="sm"
                variant="primary"
                disabled={!canRestore || restoring}
                aria-describedby={!canRestore ? "dashboard-history-restore-hint" : undefined}
                onClick={() => setConfirming(true)}
              >
                Restore revision {preview.number}
              </GammaButton>
            )}
          </>
        }
      />
      {restorable && !canRestore && <p id="dashboard-history-restore-hint" className={styles.hint}>Save or discard your edits on the canvas before restoring.</p>}
      {notice && <p role="status" className={styles.notice}>{notice}{restoredDrift && ` ${restoredDrift}`}</p>}
      {restoreError && <p role="alert" className={styles.failed}>{restoreError}</p>}

      {confirming && preview && (
        <div role="group" aria-label="Confirm restore" onKeyDown={event => { if (event.key === "Escape" && !restoring) { event.stopPropagation(); cancelConfirm() } }} className={styles.confirm}>
          <p>Restore revision {preview.number}? It becomes a new revision at the end of the line. Your current revision stays in the history.</p>
          <GammaButton ref={cancelRef} variant="secondary" size="sm" disabled={restoring} onClick={cancelConfirm}>Cancel</GammaButton>
          <GammaButton variant="primary" size="sm" disabled={restoring || !canRestore} aria-describedby={!canRestore ? "dashboard-history-confirm-hint" : undefined} onClick={() => void restore(preview.number)}>
            {restoring ? "Restoring…" : `Restore revision ${preview.number}`}
          </GammaButton>
          {!canRestore && <p id="dashboard-history-confirm-hint" className={styles.hint}>Save or discard your edits on the canvas before restoring.</p>}
        </div>
      )}

      {notThere ? (
        <LineState
          entry
          kind="failed"
          title="The history could not be read"
          className={styles.state}
          actions={unavailable ? undefined : <GammaButton size="sm" variant="secondary" onClick={() => { setLoaded(false); void loadList() }}>Try again</GammaButton>}
        >
          {notThere}
        </LineState>
      ) : !loaded ? (
        <LineState entry kind="loading" title="Loading history…" className={styles.state} />
      ) : revisions.length === 0 ? (
        <LineState entry kind="empty" title="No revisions yet" className={styles.state}>The next save creates the first one.</LineState>
      ) : (
        <>
          <div className={styles.line}>
            <LineTrack />
            <ol ref={stops} aria-label="Revisions, oldest first">
              {inOrder.map(revision => {
                const current = revision.etag === list?.currentEtag
                const drift = driftSentence(revision, queryNames)
                const between = !!ends && revision.number >= ends[0] && revision.number < ends[1]
                return (
                  <li key={revision.number} data-between={between || undefined} data-end={ends?.includes(revision.number) || undefined} data-now={current || undefined}>
                    <button
                      type="button"
                      aria-pressed={preview?.number === revision.number}
                      aria-current={current ? "true" : undefined}
                      title={`${revision.message || sourceLabel(revision)}, ${authorLabel(revision)}`}
                      onClick={() => void select(revision)}
                    >
                      <span className={styles.number}><span className={styles.hidden}>Revision </span>{revision.number}</span>
                      <i aria-hidden="true" />
                      <time dateTime={Number(revision.createdAtUnixMs) ? new Date(Number(revision.createdAtUnixMs)).toISOString() : undefined}>{dayLabel(revision)}</time>
                      <span className={styles.hidden}>
                        {current && " Current."} {whenLabel(revision)}, {authorLabel(revision)}. {sourceLabel(revision)}. {revision.message} {charts(revision.widgetCount)}. {drift}
                      </span>
                    </button>
                  </li>
                )
              })}
            </ol>
          </div>

          {preview && selectedRevision && (
            <>
              <div className={styles.sides}>
                {isCurrent && compareTarget === "current" ? picked : (
                  <>
                    {flipped ? other : picked}
                    <MoveRight aria-hidden="true" className={styles.arrow} strokeWidth={1.75} />
                    {flipped ? picked : other}
                  </>
                )}
                {revisions.length > 1 && (
                  <div className={styles.compare}>
                    {next && compareTarget !== next.number && !(next === head && compareTarget === "current") && (
                      <GammaButton size="sm" variant="quiet" onClick={() => void selectCompareTarget(String(next.number))}>Only {preview.number} to {next.number}</GammaButton>
                    )}
                    <label>
                      <span>Compare with</span>
                      <select aria-label="Compare revision with" value={String(compareTarget)} onChange={event => void selectCompareTarget(event.target.value)}>
                        <option value="current">The dashboard now</option>
                        {revisions.filter(rev => rev.number !== preview.number).map(rev => <option key={rev.number} value={String(rev.number)}>Revision {rev.number}</option>)}
                      </select>
                    </label>
                  </div>
                )}
              </div>

              {preview.status === "loading" && <p role="status" className={styles.quiet}>Loading revision…</p>}
              {preview.status === "error" && <p className={styles.failed}>This revision could not be read.</p>}
              {compareDoc?.status === "loading" && <p role="status" className={styles.quiet}>Loading comparison revision…</p>}
              {compareDoc?.status === "error" && <p className={styles.failed}>Comparison revision could not be read.</p>}

              {changes && preview.dashboard && (
                <div className={styles.columns}>
                  <div className={styles.column}>
                    <div className={styles.columnHead}>
                      <CountedTabs label="What to look at" value={looking} onChange={setLooking} options={[{ value: "layout", label: "Layout" }, { value: "definition", label: "Definition" }]} />
                      {looking === "layout" && semanticDiff && semanticDiff.totalChanges > 0 && (
                        <p className={styles.key} aria-hidden="true"><i data-mark="new" />New <i data-mark="changed" />Changed <i data-mark="gone" />Gone</p>
                      )}
                    </div>
                    {before && after && semanticDiff && (looking === "layout" ? (
                      <LayoutMap before={before} after={after} entries={semanticDiff.entries} highlighted={selectedEntry?.widgetId} />
                    ) : (
                      <Definitions before={before} after={after} beforeLabel={flipped ? otherLabel : pickedLabel} afterLabel={flipped ? pickedLabel : otherLabel} />
                    ))}
                    <p className={styles.quiet}>A version keeps how the dashboard was built, not the readings it showed then.</p>
                  </div>

                  <div className={styles.column}>
                    {semanticDiff && (
                      <>
                        <div className={styles.columnHead}>
                          <h2>{semanticDiff.totalChanges === 0 ? "No changes" : `${semanticDiff.totalChanges} ${semanticDiff.totalChanges === 1 ? "change" : "changes"}`}</h2>
                          {semanticDiff.totalChanges > 0 && <CountedTabs label="Filter semantic changes" value={categoryFilter} onChange={setCategoryFilter} options={filters} />}
                        </div>
                        {semanticDiff.totalChanges === 0 ? (
                          <p className={styles.quiet}>The two are built the same way.</p>
                        ) : filteredEntries.length === 0 ? (
                          <p className={styles.quiet}>{categoryFilter === "Data" ? "Nothing in the data changed." : "Nothing in the looks changed."}</p>
                        ) : (
                          <ol className={styles.changes} aria-label="Semantic changes">
                            {filteredEntries.map(entry => {
                              const isSelected = selectedChangeId === entry.id
                              const canFocus = !!onFocusWidget && !!entry.widgetId && canvasWidgetIds.has(entry.widgetId)
                              return (
                                <li key={entry.id} data-change-category={entry.category} data-change-domain={entry.domain}>
                                  <div>
                                    <button type="button" aria-pressed={isSelected} onClick={() => setSelectedChangeId(isSelected ? undefined : entry.id)}>{entry.field}</button>
                                    <span>{entry.category === "Data" ? "Data" : "Looks"}, {entry.domain.toLowerCase()}</span>
                                  </div>
                                  {/* A whole chart is said to be new or gone; its whole document says no more. */}
                                  {WHOLE_CHART.test(entry.path) && entry.kind !== "change" ? (
                                    <p>{entry.kind === "add" ? "New on the dashboard" : "No longer on the dashboard"}</p>
                                  ) : (
                                    <>
                                      {entry.kind !== "add" && <del>{entry.beforeText}</del>}
                                      {entry.kind !== "remove" && <ins>{entry.afterText}</ins>}
                                    </>
                                  )}
                                  {canFocus && entry.widgetId && (
                                    <GammaButton size="sm" variant="quiet" aria-label={`Focus panel ${entry.widgetTitle ?? entry.widgetId}`} onClick={() => onFocusWidget(entry.widgetId!)}>
                                      Focus panel
                                    </GammaButton>
                                  )}
                                </li>
                              )
                            })}
                          </ol>
                        )}
                        {semanticDiff.truncated && <p className={styles.quiet}>Showing the first {semanticDiff.entries.length} of {semanticDiff.totalChanges} changes.</p>}
                      </>
                    )}

                    <div className={styles.after} aria-live="polite">
                      <p>{isCurrent ? "This is the current revision." : changeSentence(changes)}</p>
                      {changes.titleTo !== undefined && <p>Title: {changes.titleFrom} → {changes.titleTo}</p>}
                      {changeCount > 0 && (
                        <ul aria-label="Widget changes">
                          {changes.added.map(title => <li key={`add-${title}`}>Added: {title}</li>)}
                          {changes.removed.map(title => <li key={`remove-${title}`}>Removed: {title}</li>)}
                          {changes.changed.map(title => <li key={`change-${title}`}>Changed: {title}</li>)}
                        </ul>
                      )}
                      {missingProvidersList.length > 0 && (
                        <p role="note">Missing data sources in this workspace: <strong>{missingProvidersList.join(", ")}</strong>. Restoring brings the charts back, but they cannot read until those sources exist.</p>
                      )}
                      {referencedQueries.length > 0 && (
                        <p>
                          It uses {referencedQueries.length} saved {referencedQueries.length === 1 ? "query" : "queries"} ({referencedQueries.map(id => queryNames.get(id) ?? id).join(", ")}). Restoring a dashboard leaves saved queries as they are now.
                        </p>
                      )}
                    </div>
                  </div>
                </div>
              )}
            </>
          )}
        </>
      )}
    </section>
  )
}

/** The rule the versions stand on. It mounts with them, so the console's line finds it. */
function LineTrack() {
  const track = useRef<HTMLDivElement>(null)
  useLineEntry(track)
  return <div ref={track} aria-hidden="true" data-line-entry className={styles.track} />
}
