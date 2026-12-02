"use client"

import { createElement, useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type KeyboardEvent } from "react"
import { ArrowLeft, Check, ChevronLeft, ChevronRight, Copy, Search } from "lucide-react"
import { stringify } from "yaml"
import gammaTheme from "../gamma/gamma-theme.module.css"
import { GammaSelect } from "../gamma/select"
import { GammaTabs } from "../gamma/tabs"
import { columnWidth, GRID_COLUMNS, rowsToPixels, STANDARD_GRID } from "../grid-geometry"
import styles from "../insights.module.css"
import { InsightsThemeToggle, useInsightsTheme } from "../insights-theme"
import { loadRepositoryWorkspace, type RepositoryWorkspace } from "../shell/lazy-panels"
import { useWidgetDefinitions, type WidgetDefinition } from "../widget-registry"
import { chartIcon } from "./chart-icons"
import { chartSourceKey, useChartSources, type ChartSourcesState } from "./chart-sources"
import { CHART_GROUPS, CHART_TYPE_NOTES, type ChartGroupId, type ChartTypeNote } from "./chart-types"
import { findSpecimen, MountWhenNear, SpecimenTile, type FoundSpecimen } from "./specimen"
import css from "./chart-browser.module.css"

const kindLabels = { metrics: "Metrics", traces: "Traces", records: "Records" } as const
type DataKind = keyof typeof kindLabels
const PANEL_ID = "chart-type-panel"
/** From this width the chart selector stands beside the chart; below it, it lies above. The stylesheet uses the same width. */
const SIDE_BY_SIDE = "(min-width: 900px)"
/** The height a preview keeps while its example loads, or when the example is gone: a tile of five rows. */
const PLACEHOLDER_ROWS = 5
/** The width of a dashboard's canvas on a wide screen, in pixels: the width the example widgets were laid out for. */
const REFERENCE_CANVAS = 1272
/** The forms a widget's source can be shown in. One choice serves the whole browser. */
type SourceFormId = "json" | "yaml" | "typescript" | "terraform"
/** `label` is what the switch shows; `name` is the form's full name, read out and used in the source's heading. */
const SOURCE_FORMS: readonly { readonly id: SourceFormId; readonly label: string; readonly name: string }[] = [
  { id: "json", label: "JSON", name: "JSON" },
  { id: "yaml", label: "YAML", name: "YAML" },
  { id: "typescript", label: "TS", name: "TypeScript" },
  { id: "terraform", label: "TF", name: "Terraform" },
]
/** The forms whose text comes from the generated chart sources file rather than from the widget itself. */
const GENERATED_FORMS: readonly SourceFormId[] = ["typescript", "terraform"]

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
    if (url.searchParams.get("chart") === next) return
    url.searchParams.set("chart", next)
    window.history.pushState(null, "", url)
    setChart(next)
  }, [])
  return [chart, open] as const
}

/**
 * Every chart type the widget library offers, as two panes of one height that fill the window. The left one lists the
 * chart types, each with an icon of its own; a search and two filters narrow it, and it scrolls on its own. The right
 * one shows the chosen chart type in tabs: one for each example, drawn from a widget of the example dashboards at the
 * size it has on its dashboard, then its settings, with when to use it at its foot. Each pane scrolls inside itself, so the two
 * stay aligned. On a narrow screen the list lies above the chart as a row that scrolls sideways, and the page scrolls.
 * It opens in place of the workspace, so it loads none of a workspace's dashboards or providers.
 */
export function ChartBrowser({ dashboardsHref, exampleHref, loadWorkspace = loadRepositoryWorkspace }: ChartBrowserProps) {
  const { resolvedTheme } = useInsightsTheme()
  const definitions = useWidgetDefinitions()
  const [workspace, setWorkspace] = useState<RepositoryWorkspace>()
  const [failed, setFailed] = useState(false)
  const [search, setSearch] = useState("")
  // The source form is one choice for the whole browser: it holds as the visitor moves between examples and chart types.
  const [sourceForm, setSourceForm] = useState<SourceFormId>("json")
  const [group, setGroup] = useState<ChartGroupId | "all">("all")
  const [kind, setKind] = useState<DataKind | "all">("all")
  const [chart, open] = useChartRoute()
  // The TypeScript programs load the first time they are chosen, and stay loaded.
  const sources = useChartSources(GENERATED_FORMS.includes(sourceForm))
  // One end for every preview, so the charts of one visit agree on what "now" is.
  const [end] = useState(() => Math.floor(Date.now() / 1000))

  useEffect(() => {
    let current = true
    loadWorkspace().then(loaded => { if (current) setWorkspace(loaded) }, () => { if (current) setFailed(true) })
    return () => { current = false }
  }, [loadWorkspace])

  // In the order of the selector: by group, then as the widget library lists them. Previous and Next follow it.
  const types = useMemo<ChartType[]>(() => {
    const order = CHART_GROUPS.map(item => item.id as string)
    return definitions.flatMap(definition => {
      const note = CHART_TYPE_NOTES[definition.id]
      return note ? [{ definition, note }] : []
    }).sort((a, b) => order.indexOf(a.note.group) - order.indexOf(b.note.group))
  }, [definitions])
  // An address without a chart type, or with one that is gone, shows the first.
  const selected = types.find(type => type.definition.id === chart) ?? types[0]
  const term = search.trim().toLowerCase()
  const visible = types.filter(type =>
    (group === "all" || type.note.group === group) &&
    (kind === "all" || type.definition.dataKind === kind) &&
    (!term || `${type.definition.label} ${type.definition.description} ${type.note.goodFor}`.toLowerCase().includes(term)))
  const filtered = group !== "all" || kind !== "all" || term !== ""
  const clear = () => { setSearch(""); setGroup("all"); setKind("all") }

  useEffect(() => {
    document.title = selected ? `${selected.definition.label} · Chart types` : "Chart types"
  }, [selected])

  return (
    <div className={`${styles.root} ${gammaTheme.scope} ${css.page}`} data-insights-theme={resolvedTheme} data-chart-browser="">
      <header className={css.header}>
        <a className={css.back} href={dashboardsHref}><ArrowLeft size={15} aria-hidden="true" /> Dashboards</a>
        <div className={css.heading}>
          <h1>Chart types</h1>
          <p>{types.length} ways to show a signal, drawn from the example dashboards with sample data.</p>
        </div>
        <span className={css.sample}>Sample data</span>
        <InsightsThemeToggle />
      </header>
      {failed ? (
        <p role="alert" className={css.notice}>The example library could not be loaded. Reload the page to try again.</p>
      ) : (
        <main className={css.main}>
          <div className={css.layout}>
          <section className={css.chooser} aria-label="Choose a chart type">
            <div className={css.filters}>
              <label className={css.search}>
                <Search size={14} aria-hidden="true" />
                <input type="search" aria-label="Search chart types" placeholder="Find a chart" value={search} onChange={event => setSearch(event.target.value)} />
              </label>
              <GammaSelect size="sm" aria-label="Chart group" value={group} onValueChange={value => setGroup(value as ChartGroupId | "all")}
                options={[{ value: "all", label: "All groups" }, ...CHART_GROUPS.map(item => ({ value: item.id, label: item.label }))]} />
              <GammaSelect size="sm" aria-label="Data kind" value={kind} onValueChange={value => setKind(value as DataKind | "all")}
                options={[{ value: "all", label: "All data" }, ...(Object.keys(kindLabels) as DataKind[]).map(value => ({ value, label: kindLabels[value] }))]} />
              <p className={css.count} role="status">
                {visible.length === types.length ? `${types.length} chart types` : `${visible.length} of ${types.length} chart types`}
                {filtered && <button type="button" onClick={clear}>Clear filters</button>}
              </p>
            </div>
            <ChartRail types={visible} selected={selected} onChoose={open} />
          </section>
          {selected && <ChartDetail key={selected.definition.id} type={selected} workspace={workspace} end={end} exampleHref={exampleHref}
            sourceForm={sourceForm} onSourceForm={setSourceForm} sources={sources} />}
          </div>
        </main>
      )}
    </div>
  )
}

function TypeIcon({ id, size }: { id: string; size: number }) {
  return createElement(chartIcon(id), { size, strokeWidth: 1.6, "aria-hidden": true })
}

function subscribeToLayout(notify: () => void) {
  if (typeof window.matchMedia !== "function") return () => {}
  const query = window.matchMedia(SIDE_BY_SIDE)
  query.addEventListener("change", notify)
  return () => query.removeEventListener("change", notify)
}
const besideChart = () => typeof window.matchMedia === "function" && window.matchMedia(SIDE_BY_SIDE).matches
const aboveChart = () => false

/**
 * The chart selector: one tab for each chart type. Beside the chart it is a list that scrolls up and down; above the
 * chart, on a narrow screen, it is a row that scrolls sideways, with a button at each end to move it a page at a time.
 * The arrow keys move along it, and Enter or a click chooses.
 */
function ChartRail({ types, selected, onChoose }: { types: readonly ChartType[]; selected: ChartType | undefined; onChoose: (id: string) => void }) {
  const rail = useRef<HTMLDivElement>(null)
  const vertical = useSyncExternalStore(subscribeToLayout, besideChart, aboveChart)
  const [edges, setEdges] = useState({ back: false, forward: false })
  const ids = types.map(type => type.definition.id).join(" ")
  const selectedId = selected?.definition.id
  // The tab stop: the chosen chart type when the filters still show it, else the first one listed.
  const stop = types.some(type => type.definition.id === selectedId) ? selectedId : types[0]?.definition.id

  // Whether there is more of the list before and after what shows, along the way it scrolls.
  const measure = useCallback(() => {
    const element = rail.current
    if (!element) return
    const next = vertical
      ? { back: element.scrollTop > 2, forward: element.scrollTop + element.clientHeight < element.scrollHeight - 2 }
      : { back: element.scrollLeft > 2, forward: element.scrollLeft + element.clientWidth < element.scrollWidth - 2 }
    setEdges(current => (current.back === next.back && current.forward === next.forward ? current : next))
  }, [vertical])

  // Bring the chosen chart type into view within the list, at once. The page itself does not move.
  const centre = useCallback(() => {
    const element = rail.current
    const tab = element?.querySelector<HTMLElement>('[aria-selected="true"]')
    if (element && tab) {
      const left = Math.max(0, tab.offsetLeft - (element.clientWidth - tab.offsetWidth) / 2)
      const top = Math.max(0, tab.offsetTop - (element.clientHeight - tab.offsetHeight) / 2)
      if (typeof element.scrollTo === "function") element.scrollTo({ left, top, behavior: "instant" })
      else { element.scrollLeft = left; element.scrollTop = top }
    }
    measure()
  }, [measure])

  useEffect(centre, [ids, selectedId, centre])

  // The list's size changes with the window, and its tabs' sizes when the fonts arrive.
  useEffect(() => {
    let current = true
    window.addEventListener("resize", centre)
    document.fonts?.ready.then(() => { if (current) centre() }, () => {})
    return () => { current = false; window.removeEventListener("resize", centre) }
  }, [centre])

  const page = (direction: 1 | -1) => {
    const element = rail.current
    if (!element) return
    const calm = typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches
    const left = element.scrollLeft + direction * Math.max(160, element.clientWidth * .8)
    if (typeof element.scrollTo === "function") element.scrollTo({ left, behavior: calm ? "auto" : "smooth" })
    else element.scrollLeft = left
  }

  // Down and Right go on, Up and Left go back, whichever way the list lies.
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const tabs = [...(rail.current?.querySelectorAll<HTMLElement>('[role="tab"]') ?? [])]
    const at = tabs.indexOf(document.activeElement as HTMLElement)
    if (at < 0 || !tabs.length) return
    const next = event.key === "ArrowRight" || event.key === "ArrowDown" ? (at + 1) % tabs.length
      : event.key === "ArrowLeft" || event.key === "ArrowUp" ? (at - 1 + tabs.length) % tabs.length
      : event.key === "Home" ? 0 : event.key === "End" ? tabs.length - 1 : -1
    if (next < 0) return
    event.preventDefault()
    tabs[next].focus()
  }

  if (!types.length) return <p className={css.empty}>No chart matches. Try another word, group or data kind.</p>
  return (
    <div className={css.railFrame} data-more-back={edges.back || undefined} data-more-forward={edges.forward || undefined}>
      {!vertical && (
        <button type="button" className={css.railStep} aria-label="Scroll the chart types back" tabIndex={-1} hidden={!edges.back} onClick={() => page(-1)}>
          <ChevronLeft size={16} aria-hidden="true" />
        </button>
      )}
      <div ref={rail} className={css.rail} role="tablist" aria-label="Chart types" aria-orientation={vertical ? "vertical" : "horizontal"} onKeyDown={onKeyDown} onScroll={measure}>
        {types.map(type => {
          const { definition, note } = type
          const chosen = definition.id === selectedId
          return (
            <button type="button" role="tab" key={definition.id} id={`chart-tab-${definition.id}`} className={css.railItem} data-chart-type={definition.id}
              aria-selected={chosen} aria-controls={PANEL_ID} tabIndex={definition.id === stop ? 0 : -1} onClick={() => onChoose(definition.id)}>
              <span className={css.railIcon}><TypeIcon id={definition.id} size={19} /></span>
              <span className={css.railText}>
                <strong>{definition.label}</strong>
                <small>{CHART_GROUPS.find(item => item.id === note.group)?.label}</small>
              </span>
            </button>
          )
        })}
      </div>
      {!vertical && (
        <button type="button" className={css.railStep} aria-label="Scroll the chart types forward" tabIndex={-1} hidden={!edges.forward} onClick={() => page(1)}>
          <ChevronRight size={16} aria-hidden="true" />
        </button>
      )}
    </div>
  )
}

/**
 * The chosen chart type: its name, then tabs, then when to use it. The tabs are its examples, named after the widgets
 * they draw, so the chart itself is what shows first, and then its settings. A tab's content scrolls inside the pane,
 * between the tab row and the foot, so the pane keeps the height of the list beside it.
 */
function ChartDetail({ type, workspace, end, exampleHref, sourceForm, onSourceForm, sources }: {
  type: ChartType; workspace: RepositoryWorkspace | undefined; end: number; exampleHref: (dashboardId: string) => string
  sourceForm: SourceFormId; onSourceForm: (form: SourceFormId) => void; sources: ChartSourcesState
}) {
  const { definition, note } = type
  const group = CHART_GROUPS.find(item => item.id === note.group)
  const fields = definition.configFields ?? []
  const examples = useMemo(() => note.specimens.map(specimen => workspace && findSpecimen(workspace.repositoryExamples, specimen)), [workspace, note])
  const [view, setView] = useState("example-0")
  const tabs = [
    ...examples.map((found, index) => ({
      id: `example-${index}`,
      // Until the library has loaded, and for an example that is gone, the tab is numbered.
      title: found?.widget.title ?? (examples.length === 1 ? "Example" : `Example ${index + 1}`),
      content: <Specimen found={found} workspace={workspace} end={end} exampleHref={exampleHref} form={sourceForm} onForm={onSourceForm} sources={sources} />,
    })),
    ...(fields.length > 0 ? [{
      id: "settings", title: "Settings",
      content: (
        <div className={css.tableScroll}>
          <table className={css.settings} aria-label={`${definition.label} settings`}>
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
      ),
    }] : []),
  ]
  return (
    <section id={PANEL_ID} role="tabpanel" aria-label={definition.label} className={css.detail} data-chart-detail={definition.id}>
      <div className={css.detailHead}>
        <span className={css.detailIcon}><TypeIcon id={definition.id} size={22} /></span>
        <div className={css.detailName}>
          <h2>{definition.label}</h2>
          <p>{definition.description}</p>
        </div>
        <p className={css.chips}>
          <span>{group?.label}</span>
          <span>{kindLabels[definition.dataKind]}</span>
          <span>{definition.type === "plugin" ? "Plugin" : "Built in"}</span>
        </p>
      </div>
      <div className={css.views}>
        <GammaTabs variant="underline" label={`${definition.label}: examples and settings`} tabs={tabs} value={view} onChange={setView} />
      </div>
      {/* When to use it stays in view under every tab, at the foot of the pane. */}
      <dl className={css.facts}>
        <div><dt>Good for</dt><dd>{note.goodFor}</dd></div>
        <div><dt>What it needs</dt><dd>{note.needs}</dd></div>
      </dl>
    </section>
  )
}

/**
 * One example widget with its source. The preview keeps the footprint the widget has on its dashboard: the same
 * height, and its share of the width or the width it has on a wide dashboard, whichever is larger, as far as the chart
 * pane allows. A widget was laid out to fit that footprint, so its chart, legend and footer fit here too, and nothing
 * runs into what follows it. More width never makes a tile's content taller, so only less is avoided. The dashboard it
 * comes from and its JSON take the room beside the preview, so a narrow example does not leave the pane empty.
 */
function Specimen({ found, workspace, end, exampleHref, form, onForm, sources }: {
  found: FoundSpecimen | undefined; workspace: RepositoryWorkspace | undefined; end: number; exampleHref: (dashboardId: string) => string
  form: SourceFormId; onForm: (form: SourceFormId) => void; sources: ChartSourcesState
}) {
  const [copied, setCopied] = useState<"" | "done" | "failed">("")
  const generated = GENERATED_FORMS.includes(form)
  const waiting = generated && sources.status === "loading"
  const entry = found && generated && sources.status === "ready" ? sources.sources[chartSourceKey(found.dashboard.id, found.widget.id)] : undefined
  const program = form === "typescript" ? entry?.typescript : form === "terraform" ? entry?.terraform : undefined
  // A form with no text for this widget shows its JSON, and says so.
  const unavailable = generated && !waiting && program === undefined
  const shown: SourceFormId = unavailable ? "json" : form
  const source = useMemo(() => {
    if (!found) return ""
    if (waiting) return "Loading…"
    if (GENERATED_FORMS.includes(shown)) return program ?? ""
    return shown === "yaml" ? stringify(found.widget, { lineWidth: 0 }) : JSON.stringify(found.widget, null, 2)
  }, [found, shown, waiting, program])
  const shownName = SOURCE_FORMS.find(item => item.id === shown)?.name ?? "JSON"
  const formName = SOURCE_FORMS.find(item => item.id === form)?.name ?? "JSON"
  const copy = () => {
    // The clipboard can be refused (a frame, an old browser). The source is on the page to select by hand.
    const settle = (state: "done" | "failed") => { setCopied(state); window.setTimeout(() => setCopied(""), 2400) }
    if (!navigator.clipboard) { settle("failed"); return }
    navigator.clipboard.writeText(source).then(() => settle("done"), () => settle("failed"))
  }
  const layout = found?.widget.layout
  const columns = layout?.w ?? GRID_COLUMNS
  const footprint = {
    "--tile-share": columns / GRID_COLUMNS,
    "--tile-width": `${Math.round(columns * columnWidth(REFERENCE_CANVAS) + (columns - 1) * STANDARD_GRID.gapX)}px`,
    "--tile-height": `${rowsToPixels(layout?.h ?? PLACEHOLDER_ROWS)}px`,
  } as CSSProperties
  return (
    <figure className={css.specimen} style={footprint}>
      <MountWhenNear className={css.preview}>
        {!workspace ? <p className={css.loading} role="status">Loading the example…</p>
          : !found ? <p className={css.loading}>This example is no longer in the library.</p>
          : <SpecimenTile workspace={workspace} found={found} end={end} />}
      </MountWhenNear>
      {found && (
        // Beside the preview when the pane has room for both, and under it when it does not.
        <figcaption className={css.source}>
          <p>From <a href={exampleHref(found.dashboard.id)}>{found.dashboard.title}</a></p>
          <div className={css.sourceHead}>
            <strong>Widget {shownName}</strong>
            <SourceFormSwitch value={form} onChange={onForm} />
            <button type="button" onClick={copy} disabled={waiting}>
              {copied === "done" ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}
              {copied === "done" ? "Copied" : copied === "failed" ? "Select it below" : "Copy"}
            </button>
          </div>
          {unavailable && <p className={css.unavailable} role="note">{unavailableReason(form, sources, formName)}</p>}
          <pre tabIndex={0} aria-label={`${found.widget.title}: widget ${shownName}`}>{source}</pre>
        </figcaption>
      )}
    </figure>
  )
}

/** One line saying why a generated form has no text for an example. A Terraform block needs a layout of four whole numbers. */
function unavailableReason(form: SourceFormId, sources: ChartSourcesState, name: string): string {
  if (sources.status === "ready" && form === "terraform") return "Terraform is not available: the widget's layout is not four whole numbers, so it has no widget block."
  return `${name} is not available for this example.`
}

/** A radio group of the source forms: Left and Right move between them, and the chosen one is the tab stop. */
function SourceFormSwitch({ value, onChange }: { value: SourceFormId; onChange: (form: SourceFormId) => void }) {
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return
    event.preventDefault()
    const at = SOURCE_FORMS.findIndex(item => item.id === value)
    const next = SOURCE_FORMS[(at + (event.key === "ArrowRight" ? 1 : -1) + SOURCE_FORMS.length) % SOURCE_FORMS.length]
    onChange(next.id)
    const buttons = event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]')
    buttons[SOURCE_FORMS.indexOf(next)]?.focus()
  }
  return (
    <div role="radiogroup" aria-label="Source form" className={css.formSwitch} onKeyDown={onKeyDown}>
      {SOURCE_FORMS.map(item => {
        const chosen = item.id === value
        return (
          <button key={item.id} type="button" role="radio" aria-label={item.name} aria-checked={chosen} tabIndex={chosen ? 0 : -1} onClick={() => onChange(item.id)}>
            {item.label}
          </button>
        )
      })}
    </div>
  )
}

export default ChartBrowser
