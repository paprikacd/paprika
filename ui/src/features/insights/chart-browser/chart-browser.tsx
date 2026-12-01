"use client"

import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { Activity, ArrowLeft, ArrowRight, BarChart3, Check, Copy, Grid2X2, LineChart, ListTree, Puzzle, Search, Table2 } from "lucide-react"
import gammaTheme from "../gamma/gamma-theme.module.css"
import styles from "../insights.module.css"
import { useInsightsTheme } from "../insights-theme"
import { loadRepositoryWorkspace, type RepositoryWorkspace } from "../shell/lazy-panels"
import { useWidgetDefinitions, type WidgetDefinition } from "../widget-registry"
import { CHART_GROUPS, CHART_TYPE_NOTES, type ChartGroupId, type ChartTypeNote } from "./chart-types"
import { findSpecimen, MountWhenNear, SpecimenTile, type FoundSpecimen } from "./specimen"
import css from "./chart-browser.module.css"

const builtinIcons = { timeseries: LineChart, bar: BarChart3, stat: Activity, table: Table2, traces: ListTree, heatmap: Grid2X2, plugin: Puzzle }
const kindLabels = { metrics: "Metrics", traces: "Traces", records: "Records" } as const
/** The room a card's heading takes, so the grid can give a card the rows its preview needs. */
const CARD_HEAD = 84
const CARD_PREVIEW = 280
const GRID_ROW = 8
const GRID_GAP = 16

interface ChartType {
  readonly definition: WidgetDefinition
  readonly note: ChartTypeNote
}

export interface ChartBrowserProps {
  /** Where "Dashboards" goes: the workspace this browser was opened from. */
  dashboardsHref: string
  /** The link that opens one sample dashboard. */
  exampleHref: (dashboardId: string) => string
  /** Loads the example library and its sample data. Tests pass their own. */
  loadWorkspace?: () => Promise<RepositoryWorkspace>
}

/** The chart type in the address, kept in step with Back and Forward. */
function useChartRoute() {
  const read = () => (typeof window === "undefined" ? "" : new URLSearchParams(window.location.search).get("chart") ?? "")
  const [chart, setChart] = useState(read)
  useEffect(() => {
    const sync = () => setChart(read())
    window.addEventListener("popstate", sync)
    return () => window.removeEventListener("popstate", sync)
  }, [])
  const open = useCallback((next: string) => {
    const url = new URL(window.location.href)
    if (next) url.searchParams.set("chart", next)
    else url.searchParams.delete("chart")
    window.history.pushState(null, "", url)
    setChart(next)
    window.scrollTo(0, 0)
  }, [])
  return [chart, open] as const
}

/**
 * Every chart type the widget library offers, each drawn from a widget of the example dashboards with sample data.
 * It opens in place of the workspace, so it loads none of a workspace's dashboards or providers.
 */
export function ChartBrowser({ dashboardsHref, exampleHref, loadWorkspace = loadRepositoryWorkspace }: ChartBrowserProps) {
  const { resolvedTheme } = useInsightsTheme()
  const definitions = useWidgetDefinitions()
  const [workspace, setWorkspace] = useState<RepositoryWorkspace>()
  const [failed, setFailed] = useState(false)
  const [search, setSearch] = useState("")
  const [group, setGroup] = useState<ChartGroupId | "all">("all")
  const [chart, open] = useChartRoute()
  // One end for every preview, so the charts of one visit agree on what "now" is.
  const [end] = useState(() => Math.floor(Date.now() / 1000))

  useEffect(() => {
    let current = true
    loadWorkspace().then(loaded => { if (current) setWorkspace(loaded) }, () => { if (current) setFailed(true) })
    return () => { current = false }
  }, [loadWorkspace])

  // In the order of the page: by group, then as the widget library lists them. Previous and Next follow it.
  const types = useMemo<ChartType[]>(() => {
    const order = CHART_GROUPS.map(item => item.id as string)
    return definitions.flatMap(definition => {
      const note = CHART_TYPE_NOTES[definition.id]
      return note ? [{ definition, note }] : []
    }).sort((a, b) => order.indexOf(a.note.group) - order.indexOf(b.note.group))
  }, [definitions])
  const selected = types.find(type => type.definition.id === chart)
  const term = search.trim().toLowerCase()
  const matches = (type: ChartType) =>
    (group === "all" || type.note.group === group) &&
    (!term || `${type.definition.label} ${type.definition.description} ${type.note.goodFor}`.toLowerCase().includes(term))
  const visible = types.filter(matches)

  useEffect(() => {
    document.title = selected ? `${selected.definition.label} · Chart types` : "Chart types"
  }, [selected])

  // Moving between the list and a chart type replaces what had focus. Focus goes to the new view's heading, or back to
  // the card that was opened, so a keyboard or screen reader user continues from where the view changed.
  const page = useRef<HTMLDivElement>(null)
  const opened = useRef("")
  const routed = useRef(false)
  useEffect(() => {
    if (!routed.current) { routed.current = true; opened.current = chart; return }
    const root = page.current
    const card = chart ? undefined : [...(root?.querySelectorAll<HTMLElement>("[data-chart-type]") ?? [])].find(item => item.dataset.chartType === opened.current)
    ;(card?.querySelector<HTMLElement>("button") ?? root?.querySelector<HTMLElement>("h1"))?.focus()
    if (chart) opened.current = chart
  }, [chart])

  return (
    <div ref={page} className={`${styles.root} ${gammaTheme.scope} ${css.page}`} data-insights-theme={resolvedTheme} data-chart-browser="">
      <header className={css.header}>
        <a className={css.back} href={dashboardsHref}><ArrowLeft size={15} aria-hidden="true" /> Dashboards</a>
        <div className={css.heading}>
          {selected ? (
            <nav aria-label="Breadcrumb" className={css.crumbs}>
              <button type="button" onClick={() => open("")}>Chart types</button>
              <span aria-hidden="true">/</span>
              <span aria-current="page">{selected.definition.label}</span>
            </nav>
          ) : (
            <h1 tabIndex={-1}>Chart types</h1>
          )}
        </div>
        <span className={css.sample}>Sample data</span>
      </header>
      {failed ? (
        <p role="alert" className={css.notice}>The example library could not be loaded. Reload the page to try again.</p>
      ) : selected ? (
        <ChartDetail key={selected.definition.id} type={selected} types={types} workspace={workspace} end={end} exampleHref={exampleHref} onOpen={open} />
      ) : (
        <main className={css.main}>
          <p className={css.lede}>
            {types.length} ways to show a signal. Each preview is a widget from the example dashboards, drawn with sample data. Choose one to see what it is good for, what data it needs and its settings.
          </p>
          <div className={css.filters}>
            <label className={css.search}>
              <Search size={14} aria-hidden="true" />
              <input type="search" aria-label="Search chart types" placeholder="Find a chart" value={search} onChange={event => setSearch(event.target.value)} />
            </label>
            <div className={css.groups} role="group" aria-label="Chart groups">
              <button type="button" aria-pressed={group === "all"} onClick={() => setGroup("all")}>All <span>{types.length}</span></button>
              {CHART_GROUPS.map(item => (
                <button type="button" key={item.id} aria-pressed={group === item.id} onClick={() => setGroup(item.id)}>
                  {item.label} <span>{types.filter(type => type.note.group === item.id).length}</span>
                </button>
              ))}
            </div>
          </div>
          {!visible.length && <p className={css.notice} role="status">No chart matches. Try another word or group.</p>}
          {CHART_GROUPS.filter(item => visible.some(type => type.note.group === item.id)).map(item => (
            <section key={item.id} aria-labelledby={`chart-group-${item.id}`} className={css.section}>
              <h2 id={`chart-group-${item.id}`}>{item.label}</h2>
              <div className={css.grid}>
                {visible.filter(type => type.note.group === item.id).map(type => (
                  <ChartCard key={type.definition.id} type={type} workspace={workspace} end={end} onOpen={open} />
                ))}
              </div>
            </section>
          ))}
        </main>
      )}
    </div>
  )
}

function TypeIcon({ definition, size }: { definition: WidgetDefinition; size: number }) {
  const Icon = definition.icon ?? builtinIcons[definition.type]
  return <Icon size={size} strokeWidth={1.6} aria-hidden="true" />
}

function Preview({ workspace, found, end, height }: { workspace: RepositoryWorkspace | undefined; found: FoundSpecimen | undefined; end: number; height: number }) {
  return (
    <MountWhenNear className={css.preview} style={{ height }}>
      {!workspace ? <p className={css.loading} role="status">Loading the example…</p>
        : !found ? <p className={css.loading}>This example is no longer in the library.</p>
        : <SpecimenTile workspace={workspace} found={found} end={end} />}
    </MountWhenNear>
  )
}

function ChartCard({ type, workspace, end, onOpen }: { type: ChartType; workspace: RepositoryWorkspace | undefined; end: number; onOpen: (id: string) => void }) {
  const { definition, note } = type
  const found = useMemo(() => workspace && findSpecimen(workspace.repositoryExamples, note.specimens[0]), [workspace, note])
  const height = note.height ?? CARD_PREVIEW
  // The grid has short rows; a card spans as many as its heading and preview need, so cards of any height pack tightly.
  const rows = Math.ceil((CARD_HEAD + height + GRID_GAP) / GRID_ROW)
  return (
    <article className={css.card} style={{ gridRowEnd: `span ${rows}` }} data-chart-type={definition.id} data-wide={note.wide || undefined}>
      <button type="button" className={css.cardHead} onClick={() => onOpen(definition.id)}>
        <span className={css.cardTitle}>
          <TypeIcon definition={definition} size={17} />
          <strong>{definition.label}</strong>
          <span className={css.kind}>{kindLabels[definition.dataKind]}</span>
        </span>
        <span className={css.cardText}>{definition.description}</span>
      </button>
      <Preview workspace={workspace} found={found} end={end} height={height} />
    </article>
  )
}

function ChartDetail({ type, types, workspace, end, exampleHref, onOpen }: {
  type: ChartType; types: ChartType[]; workspace: RepositoryWorkspace | undefined; end: number
  exampleHref: (dashboardId: string) => string; onOpen: (id: string) => void
}) {
  const { definition, note } = type
  const index = types.indexOf(type)
  const previous = types[index - 1], next = types[index + 1]
  const group = CHART_GROUPS.find(item => item.id === note.group)
  const fields = definition.configFields ?? []
  return (
    <main className={css.main}>
      <div className={css.detailHead}>
        <span className={css.detailIcon}><TypeIcon definition={definition} size={24} /></span>
        <div>
          <h1 tabIndex={-1}>{definition.label}</h1>
          <p>{definition.description}</p>
          <p className={css.chips}>
            <span>{group?.label}</span>
            <span>{kindLabels[definition.dataKind]}</span>
            <span>{definition.type === "plugin" ? "Plugin" : "Built in"}</span>
          </p>
        </div>
      </div>
      <dl className={css.facts}>
        <div><dt>Good for</dt><dd>{note.goodFor}</dd></div>
        <div><dt>What it needs</dt><dd>{note.needs}</dd></div>
      </dl>
      <h2 className={css.detailLabel}>{note.specimens.length === 1 ? "Example" : "Examples"}</h2>
      <div className={css.specimens}>
        {note.specimens.map(specimen => (
          <Specimen key={`${specimen.dashboard}/${specimen.widget}`} found={workspace && findSpecimen(workspace.repositoryExamples, specimen)} workspace={workspace} end={end}
            height={Math.max(note.height ?? 0, 380)} exampleHref={exampleHref} />
        ))}
      </div>
      {fields.length > 0 && (
        <section aria-labelledby="chart-settings">
          <h2 id="chart-settings" className={css.detailLabel}>Settings</h2>
          <div className={css.tableScroll}>
            <table className={css.settings}>
              <thead><tr><th scope="col">Setting</th><th scope="col">Kind</th><th scope="col">Notes</th></tr></thead>
              <tbody>
                {fields.map(field => (
                  <tr key={field.key}>
                    <th scope="row">{field.label}<code>{field.key}</code></th>
                    <td>{field.kind === "select" ? (field.options ?? []).map(option => option.label).join(", ") : field.kind === "boolean" ? "On or off"
                      : field.kind === "number" ? `Number${field.min !== undefined && field.max !== undefined ? `, ${field.min} to ${field.max}` : ""}` : "Text"}</td>
                    <td>{field.help ?? ""}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
      <nav className={css.pager} aria-label="Other chart types">
        {previous ? <button type="button" onClick={() => onOpen(previous.definition.id)}><ArrowLeft size={14} aria-hidden="true" /> {previous.definition.label}</button> : <span />}
        {next ? <button type="button" onClick={() => onOpen(next.definition.id)}>{next.definition.label} <ArrowRight size={14} aria-hidden="true" /></button> : <span />}
      </nav>
    </main>
  )
}

function Specimen({ found, workspace, end, height, exampleHref }: {
  found: FoundSpecimen | undefined; workspace: RepositoryWorkspace | undefined; end: number; height: number; exampleHref: (dashboardId: string) => string
}) {
  const [copied, setCopied] = useState<"" | "done" | "failed">("")
  const source = useMemo(() => (found ? JSON.stringify(found.widget, null, 2) : ""), [found])
  const copy = () => {
    // The clipboard can be refused (a frame, an old browser). The JSON is on the page to select by hand.
    const settle = (state: "done" | "failed") => { setCopied(state); window.setTimeout(() => setCopied(""), 2400) }
    if (!navigator.clipboard) { settle("failed"); return }
    navigator.clipboard.writeText(source).then(() => settle("done"), () => settle("failed"))
  }
  return (
    <figure className={css.specimen}>
      <Preview workspace={workspace} found={found} end={end} height={height} />
      {found && (
        <figcaption>
          <span>From <a href={exampleHref(found.dashboard.id)}>{found.dashboard.title}</a></span>
          <button type="button" onClick={copy}>
            {copied === "done" ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}
            {copied === "done" ? "Copied" : copied === "failed" ? "Copy from the JSON below" : "Copy widget JSON"}
          </button>
          <details>
            <summary>Widget JSON</summary>
            <pre tabIndex={0}>{source}</pre>
          </details>
        </figcaption>
      )}
    </figure>
  )
}

export default ChartBrowser
