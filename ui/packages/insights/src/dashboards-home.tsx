// The library as a page: every dashboard in one table, with what the sidebar's tree offers for each.
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react"
import { ArrowDown, ArrowUp, Braces, Copy, FolderInput, History, LayoutTemplate, Library, MoreHorizontal, Search, Settings2, Trash2 } from "lucide-react"
import { managerName, type ManagedRecord } from "./client"
import { normalizeFolder } from "./dashboard-library"
import { GammaActionMenu, type GammaActionMenuItem } from "./gamma/action-menu"
import { GammaButton } from "./gamma/button"
import { GammaSelect } from "./gamma/select"
import { lockBodyScroll } from "./gamma/scroll-lock"
import { CountedTabs, LineState, PageBody, PageHead } from "./page/page"
import { usePortalContainer } from "./platform/portal-container"
import type { Dashboard } from "./schema"
import "./lazy-style-boundary.css?dashboards-home"
import styles from "./dashboards-home.module.css"

type View = "all" | "here" | "elsewhere"
type SortKey = "title" | "folder" | "charts"

const plural = (count: number, one: string, many = `${one}s`) => `${count} ${count === 1 ? one : many}`

/** How the library stands, in one sentence. A folder is counted once, whatever is nested under it. */
export function librarySentence(dashboards: readonly Dashboard[]): string {
  if (!dashboards.length) return "No dashboards yet. Make the first one, or start from an example."
  const folders = new Set(dashboards.flatMap((item) => (item.folder ? [item.folder] : []))).size
  const loose = dashboards.filter((item) => !item.folder).length
  const count = plural(dashboards.length, "dashboard")
  if (!folders) return `${count}, not in folders.`
  return `${count} in ${plural(folders, "folder")}${loose ? `, ${loose} of them outside any folder` : ""}.`
}

/** Where a dashboard is kept: in this workspace, or by the tool that applies it. */
function keptIn(record: ManagedRecord | undefined): string {
  return record ? `By ${managerName(record.manager)}` : "Here"
}

/** The rows a view, a folder, a project and a search leave, in the chosen order. */
export function libraryRows(
  dashboards: readonly Dashboard[],
  managed: Record<string, ManagedRecord>,
  options: { view: View; folder: string; project: string; search: string; sort: SortKey; descending: boolean },
): Dashboard[] {
  const needle = options.search.trim().toLowerCase()
  const rows = dashboards.filter((item) => {
    if (options.view === "here" && managed[item.id]) return false
    if (options.view === "elsewhere" && !managed[item.id]) return false
    if (options.folder && item.folder !== options.folder && !item.folder?.startsWith(`${options.folder}/`)) return false
    if (options.project && (item.project ?? "") !== options.project) return false
    return !needle || `${item.title} ${item.description ?? ""} ${item.folder ?? ""} ${item.project ?? ""}`.toLowerCase().includes(needle)
  })
  const by = (a: Dashboard, b: Dashboard) =>
    options.sort === "charts" ? a.widgets.length - b.widgets.length
      : options.sort === "folder" ? (a.folder ?? "").localeCompare(b.folder ?? "")
        : a.title.localeCompare(b.title)
  return rows.sort((a, b) => (options.descending ? by(b, a) : by(a, b)) || a.title.localeCompare(b.title))
}

export interface DashboardsHomeProps {
  dashboards: Dashboard[]
  /** Ownership records by dashboard id. */
  managed: Record<string, ManagedRecord>
  /** The open dashboard's title while it holds unsaved changes. */
  unsaved?: string
  /** The workspace's name and its one detail, such as how many data sources it has. */
  environment: string
  environmentDetail: string
  /** Messages about the last action. */
  notices?: ReactNode
  busy: boolean
  historyAvailable: boolean
  startersAvailable: boolean
  /** Goes back to the dashboard that holds the unsaved changes. */
  onReturn: () => void
  onOpen: (dashboard: Dashboard) => void
  onNew: () => void
  onMove: (id: string, folder?: string) => void
  onDuplicate: (dashboard: Dashboard) => void
  onDelete: (dashboard: Dashboard) => void
  /** Opens the dashboard with one of its panels. */
  onOpenPanel: (dashboard: Dashboard, panel: "history" | "source" | "manage") => void
  onExamples: () => void
  onStarters: () => void
  /** The open dashboard's own source and the library's import and export. */
  onSource: () => void
  onManage: () => void
  onAlerts: () => void
  onExplore: () => void
  onLogs: () => void
}

export function DashboardsHome(props: DashboardsHomeProps) {
  const { dashboards, managed, unsaved, busy } = props
  const [view, setView] = useState<View>("all")
  const [folder, setFolder] = useState("")
  const [project, setProject] = useState("")
  const [search, setSearch] = useState("")
  const [sort, setSort] = useState<{ key: SortKey; descending: boolean }>({ key: "title", descending: false })
  const [moving, setMoving] = useState<Dashboard>()

  const folders = useMemo(() => [...new Set(dashboards.flatMap((item) => (item.folder ? [item.folder] : [])))].sort((a, b) => a.localeCompare(b)), [dashboards])
  const projects = useMemo(() => [...new Set(dashboards.flatMap((item) => (item.project ? [item.project] : [])))].sort((a, b) => a.localeCompare(b)), [dashboards])
  const elsewhere = dashboards.filter((item) => managed[item.id]).length
  // A pick whose last dashboard is gone falls back to everything.
  const inFolder = folders.includes(folder) ? folder : ""
  const inProject = projects.includes(project) ? project : ""
  const shown = view === "elsewhere" && !elsewhere ? "all" : view
  const rows = useMemo(
    () => libraryRows(dashboards, managed, { view: shown, folder: inFolder, project: inProject, search, sort: sort.key, descending: sort.descending }),
    [dashboards, managed, shown, inFolder, inProject, search, sort],
  )

  const actionsFor = (item: Dashboard): GammaActionMenuItem[] => [
    { id: "duplicate", label: "Duplicate", icon: <Copy size={15} />, disabled: busy, onSelect: () => props.onDuplicate(item) },
    ...(managed[item.id]
      ? []
      : [{ id: "move", label: "Move to a folder", icon: <FolderInput size={15} />, disabled: busy, onSelect: () => setMoving(item) }]),
    ...(props.historyAvailable ? [{ id: "history", label: "History", icon: <History size={15} />, onSelect: () => props.onOpenPanel(item, "history") }] : []),
    { id: "source", label: "Dashboard as code", icon: <Braces size={15} />, onSelect: () => props.onOpenPanel(item, "source") },
    { id: "details", label: "Name, folder and variables", icon: <Settings2 size={15} />, onSelect: () => props.onOpenPanel(item, "manage") },
    { id: "delete", label: "Delete", icon: <Trash2 size={15} />, danger: true, disabled: busy, onSelect: () => props.onDelete(item) },
  ]

  const heading = (key: SortKey, label: string, className?: string) => (
    <th scope="col" className={className} aria-sort={sort.key === key ? (sort.descending ? "descending" : "ascending") : undefined}>
      <button type="button" onClick={() => setSort({ key, descending: sort.key === key && !sort.descending })}>
        {label}
        {sort.key === key ? (sort.descending ? <ArrowDown size={13} aria-hidden="true" /> : <ArrowUp size={13} aria-hidden="true" />) : null}
      </button>
    </th>
  )

  return (
    <div className={styles.home}>
      <PageHead
        title="Insights"
        say={
          <>
            {librarySentence(dashboards)}
            {unsaved ? (
              <>
                {" "}{unsaved} has unsaved changes.{" "}
                <button type="button" className={styles.link} onClick={props.onReturn}>Go back to it</button>
              </>
            ) : null}
          </>
        }
        actions={
          <>
            <span className={styles.places}>
              <GammaButton data-panel-opener="alerts" size="sm" variant="quiet" onClick={props.onAlerts}>Alerts</GammaButton>
              <GammaButton data-panel-opener="explore" size="sm" variant="quiet" onClick={props.onExplore}>Explore</GammaButton>
              <GammaButton data-panel-opener="logs" size="sm" variant="quiet" onClick={props.onLogs}>Logs</GammaButton>
            </span>
            <GammaButton data-panel-opener="examples" size="sm" variant="quiet" onClick={props.onExamples}>Examples</GammaButton>
            <GammaActionMenu
              label="More for the library"
              openerName="library-more"
              trigger={<MoreHorizontal size={18} aria-hidden="true" />}
              className={styles.more}
              items={[
                ...(props.startersAvailable ? [{ id: "starters", label: "Start from a template", icon: <LayoutTemplate size={15} />, onSelect: props.onStarters }] : []),
                { id: "source", label: "Dashboard as code", description: "Paste or edit a dashboard document", icon: <Braces size={15} />, onSelect: props.onSource },
                { id: "manage", label: "Import and export", description: "The whole library, with its saved queries", icon: <Library size={15} />, onSelect: props.onManage },
              ]}
            />
            <GammaButton size="sm" variant="primary" disabled={busy} onClick={props.onNew}>New dashboard</GammaButton>
          </>
        }
      />
      <PageBody className={styles.body}>
        {props.notices}
        {dashboards.length === 0 ? (
          <LineState kind="empty" title="No dashboards yet">A saved dashboard is listed here with its folder and what it shows.</LineState>
        ) : (
          <>
            <div className={styles.tools}>
              <CountedTabs
                label="Which dashboards"
                value={shown}
                onChange={setView}
                options={[
                  { value: "all", label: "All", count: dashboards.length },
                  ...(elsewhere
                    ? [
                        { value: "here" as const, label: "Kept here", count: dashboards.length - elsewhere },
                        { value: "elsewhere" as const, label: "Kept as code", count: elsewhere },
                      ]
                    : []),
                ]}
              />
              {folders.length > 1 && (
                <GammaSelect size="sm" aria-label="Folder" value={inFolder} onValueChange={setFolder}
                  options={[{ value: "", label: "All folders" }, ...folders.map((value) => ({ value, label: value }))]} />
              )}
              {projects.length > 0 && (
                <GammaSelect size="sm" aria-label="Filter dashboards by project" value={inProject} onValueChange={setProject}
                  options={[{ value: "", label: "All projects" }, ...projects.map((value) => ({ value, label: value }))]} />
              )}
              <label className={styles.search}>
                <Search size={16} aria-hidden="true" />
                <input type="search" aria-label="Search dashboards" placeholder="Find a dashboard" value={search} onChange={(event) => setSearch(event.target.value)} />
              </label>
            </div>
            <table className={styles.table} aria-label="Dashboards">
              <thead>
                <tr>
                  {heading("title", "Dashboard")}
                  <th scope="col">What it shows</th>
                  {heading("folder", "Folder")}
                  {heading("charts", "Charts", styles.number)}
                  <th scope="col">Kept</th>
                  <th scope="col"><span className={styles.hidden}>Actions</span></th>
                </tr>
              </thead>
              <tbody>
                {rows.map((item) => {
                  const record = managed[item.id]
                  return (
                    <tr key={item.id} data-dashboard-id={item.id}>
                      <th scope="row">
                        <button type="button" className={styles.name} onClick={() => props.onOpen(item)}>{item.title}</button>
                        {item.project ? <span className={styles.project}>{item.project}</span> : null}
                      </th>
                      <td className={styles.shows}>{item.description ? <span title={item.description}>{item.description}</span> : null}</td>
                      <td>{item.folder ?? <span className={styles.none}>None</span>}</td>
                      <td className={styles.number}>{item.widgets.length}<span className={styles.unit}>{item.widgets.length === 1 ? " chart" : " charts"}</span></td>
                      <td title={record?.source}><span className={styles.unit}>Kept: </span>{keptIn(record)}</td>
                      <td className={styles.act}>
                        <GammaActionMenu label={`Actions for ${item.title}`} trigger={<MoreHorizontal size={18} aria-hidden="true" />} items={actionsFor(item)} />
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
            {rows.length === 0 && <p className={styles.nothing}>No dashboards match your search.</p>}
          </>
        )}
        <footer className={styles.foot}>
          <span>{dashboards.length > 0 ? `${rows.length} of ${dashboards.length}` : null}</span>
          <span className={styles.environment}><strong>{props.environment}</strong><span>{props.environmentDetail}</span></span>
        </footer>
      </PageBody>
      {moving && (
        <MoveDialog
          dashboard={moving}
          folders={folders}
          onClose={() => setMoving(undefined)}
          onMove={(next) => {
            setMoving(undefined)
            props.onMove(moving.id, next)
          }}
        />
      )}
    </div>
  )
}

function MoveDialog({ dashboard, folders, onMove, onClose }: { dashboard: Dashboard; folders: string[]; onMove: (folder?: string) => void; onClose: () => void }) {
  const id = useId()
  const dialog = useRef<HTMLDialogElement>(null)
  const [folder, setFolder] = useState(dashboard.folder ?? "")
  const scrollRoot = usePortalContainer()
  useEffect(() => {
    const element = dialog.current
    if (!element) return
    element.showModal()
    const unlock = lockBodyScroll(scrollRoot)
    return () => {
      element.close()
      unlock()
    }
  }, [scrollRoot])
  return (
    <dialog ref={dialog} className={styles.dialog} aria-labelledby={`${id}-title`} onKeyDown={(event) => event.stopPropagation()} onCancel={(event) => { event.preventDefault(); onClose() }}>
      <form onSubmit={(event) => { event.preventDefault(); onMove(normalizeFolder(folder)) }}>
        <h2 id={`${id}-title`}>Move {dashboard.title}</h2>
        <label htmlFor={`${id}-folder`}>Folder</label>
        <input id={`${id}-folder`} list={`${id}-folders`} value={folder} maxLength={160} autoComplete="off" autoFocus onChange={(event) => setFolder(event.target.value)} />
        <datalist id={`${id}-folders`}>{folders.map((value) => <option key={value} value={value} />)}</datalist>
        <p>Pick a folder or type a new one. A slash makes a folder inside a folder; leave it empty for no folder.</p>
        <div className={styles.dialogActions}>
          <GammaButton onClick={onClose}>Cancel</GammaButton>
          <GammaButton type="submit" variant="primary" disabled={normalizeFolder(folder) === dashboard.folder}>Move</GammaButton>
        </div>
      </form>
    </dialog>
  )
}
