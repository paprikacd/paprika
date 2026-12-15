"use client"

import { createElement, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type KeyboardEvent, type ReactNode } from "react"
import { ArrowLeft, Check, ChevronLeft, ChevronRight, Copy, Image as ImageIcon, MessageSquareCode, RotateCcw, Search, Shuffle, Sparkles } from "lucide-react"
import { stringify } from "yaml"
import gammaTheme from "../gamma/gamma-theme.module.css"
import { GammaSelect } from "../gamma/select"
import { GammaTabs } from "../gamma/tabs"
import { columnWidth, GRID_COLUMNS, rowsToPixels, STANDARD_GRID } from "../grid-geometry"
import styles from "../insights.module.css"
import { InsightsThemeToggle, useInsightsTheme } from "../insights-theme"
import type { Widget } from "../schema"
import { seriesHex, type SeriesPaletteName } from "../series-palette"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import { useWidgetDefinitions, type WidgetDefinition } from "../widget-registry"
import { chartIcon } from "./chart-icons"
import { chartSourceKey, useChartSources, type ChartSourcesState } from "./chart-sources"
import { CHART_GROUPS, CHART_TYPE_NOTES, type ChartGroupId, type ChartTypeNote } from "./chart-types"
import { findSpecimen, MountWhenNear, SpecimenTile, type FoundSpecimen } from "./specimen"
import {
  applyStyleLook,
  applyWidgetStylePatch,
  availableTooltipPresets,
  buildStaticReferenceLines,
  buildThresholdsForScheme,
  buildTooltipViewPreset,
  COLOR_RAMP_OPTIONS,
  describeWidgetStyle,
  inferTooltipPresetId,
  MAP_REGION_OPTIONS,
  PALETTE_OPTIONS,
  randomizeWidgetStyle,
  randomizeWidgetTooltip,
  RESOURCE_LABEL_THEME_OPTIONS,
  SLO_COLOR_PRESETS,
  STYLE_LOOKS,
  THRESHOLD_COLOR_SCHEMES,
  TOOLTIP_HEIGHT_OPTIONS,
  TOOLTIP_PLACEMENT_OPTIONS,
  widgetKindId,
  type CellSizeOption,
  type CurveOption,
  type GridStyleOption,
  type MapRegionOption,
  type MapStyleOption,
  type PipelineStyleOption,
  type PlacementColorByOption,
  type PlacementGroupByOption,
  type RecordCardMediaOption,
  type RecordCardStyleOption,
  type RecordGaugeModeOption,
  type RecordSparklineStyleOption,
  type RecordStatusStyleOption,
  type ResourceLabelThemeOption,
  type StatToneOption,
  type TableDisplayOption,
  type TooltipHeightOption,
  type TooltipPlacementOption,
  type TooltipPresetId,
  type TraceColorModeOption,
  type TraceIconModeOption,
  type TraceViewOption,
  type TreemapSizeByOption,
  type WidgetStylePatch,
} from "./style-randomizer"
import type { ColorRampName } from "../density-palette"
import { TraceIconConfigEditor } from "../trace-icon-config-editor"
import css from "./chart-browser.module.css"
import { HostLink, hostLinksNavigate, useHostBridge } from "../platform/host-bridge"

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

// Its own loader for the example library, rather than the shell's lazy-panels module, whose other loaders would bring
// every workspace panel (the editors, Build with AI, history) into the embed's bundle.
const loadRepositoryWorkspace = (): Promise<RepositoryWorkspace> => import("../repository-workspace")

export interface ChartBrowserProps {
  /** Where "Dashboards" goes: the workspace this browser was opened from. */
  dashboardsHref: string
  /** The link that opens one sample dashboard. */
  exampleHref: (dashboardId: string) => string
  /** Loads the example library and its sample data. Tests pass their own. */
  loadWorkspace?: () => Promise<RepositoryWorkspace>
}

/**
 * A link to another Insights page. Embedded (memory routing), it goes out through the host bridge's onNavigate; with no
 * onNavigate, HostLink renders it inert, so the host page never moves.
 */
function PageLink({ href, className, children }: { href: string; className?: string; children: ReactNode }) {
  return useHostBridge().routing === "memory"
    ? <HostLink className={className} href={href}>{children}</HostLink>
    : <a className={className} href={href}>{children}</a>
}

/**
 * The chart type in the address, kept in step with Back and Forward. Under the host bridge's memory routing (the embed)
 * it starts from the bridge's initialView and stays in memory: the host's address and history are never written.
 */
function useChartRoute() {
  const bridge = useHostBridge()
  const memory = bridge.routing === "memory"
  const [chart, setChart] = useState(() =>
    typeof window === "undefined" ? "" : new URLSearchParams(memory ? bridge.initialView ?? "" : window.location.search).get("chart") ?? "")
  useEffect(() => {
    if (memory) return
    const sync = () => setChart(new URLSearchParams(window.location.search).get("chart") ?? "")
    window.addEventListener("popstate", sync)
    return () => window.removeEventListener("popstate", sync)
  }, [memory])
  const open = useCallback((next: string) => {
    if (memory) {
      setChart(next)
      return
    }
    const url = new URL(window.location.href)
    if (url.searchParams.get("chart") === next) return
    url.searchParams.set("chart", next)
    window.history.pushState(null, "", url)
    setChart(next)
  }, [memory])
  return [chart, open, memory] as const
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
  const [chart, open, memoryRouting] = useChartRoute()
  // Embedded with no onNavigate there is nowhere to go back to, so there is no back link.
  const canLeave = hostLinksNavigate(useHostBridge())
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

  const pageRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    // An embedded browser leaves the host page's title alone.
    if (memoryRouting) return
    document.title = selected ? `${selected.definition.label} · Chart types` : "Chart types"
  }, [selected, memoryRouting])

  useLayoutEffect(() => {
    const el = pageRef.current
    if (!el || typeof window === "undefined") return
    const syncTop = () => {
      const top = Math.max(0, Math.round(el.getBoundingClientRect().top))
      el.style.setProperty("--chart-browser-top", `${top}px`)
    }
    syncTop()
    window.addEventListener("resize", syncTop)
    const observer = typeof ResizeObserver !== "undefined" ? new ResizeObserver(syncTop) : null
    if (observer && el.parentElement) observer.observe(el.parentElement)
    return () => {
      window.removeEventListener("resize", syncTop)
      observer?.disconnect()
    }
  }, [])

  return (
    <div ref={pageRef} className={`${styles.root} ${gammaTheme.scope} ${css.page}`} data-insights-theme={resolvedTheme} data-chart-browser="">
      <header className={css.header}>
        {canLeave && <PageLink className={css.back} href={dashboardsHref}><ArrowLeft size={15} aria-hidden="true" /> Dashboards</PageLink>}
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
    ...examples.map((found, index) => {
      const tabId = `example-${index}`
      return {
        id: tabId,
        // Until the library has loaded, and for an example that is gone, the tab is numbered.
        title: found?.widget.title ?? (examples.length === 1 ? "Example" : `Example ${index + 1}`),
        content: <Specimen active={view === tabId} found={found} workspace={workspace} end={end} exampleHref={exampleHref} form={sourceForm} onForm={onSourceForm} sources={sources} />,
      }
    }),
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
function Specimen({ active, found, workspace, end, exampleHref, form, onForm, sources }: {
  active: boolean; found: FoundSpecimen | undefined; workspace: RepositoryWorkspace | undefined; end: number; exampleHref: (dashboardId: string) => string
  form: SourceFormId; onForm: (form: SourceFormId) => void; sources: ChartSourcesState
}) {
  const [copied, setCopied] = useState<"" | "done" | "failed">("")
  const [styledWidget, setStyledWidget] = useState<Widget | null>(null)
  const [activeLook, setActiveLook] = useState<string>("")
  const [autoHeightPx, setAutoHeightPx] = useState<number | null>(null)
  const seedCounter = useRef(1)

  const baseWidgetId = found ? `${found.dashboard.id}:${found.widget.id}` : ""
  // Another specimen drops the randomized look and measured height, reset while rendering so no frame mixes them.
  const [lookFor, setLookFor] = useState(baseWidgetId)
  if (lookFor !== baseWidgetId) {
    setLookFor(baseWidgetId)
    setStyledWidget(null)
    setActiveLook("")
    setAutoHeightPx(null)
  }

  const effectiveFound = useMemo<FoundSpecimen | undefined>(() => {
    if (!found) return undefined
    if (!styledWidget) return found
    return { ...found, widget: styledWidget }
  }, [found, styledWidget])

  const activeWidget = effectiveFound?.widget
  const isCustomized = styledWidget !== null

  const handleRandomise = useCallback(() => {
    if (!found) return
    seedCounter.current += 1
    const nextSeed = seedCounter.current * 2654435761 + found.widget.id.length * 97
    setStyledWidget((current) => randomizeWidgetStyle(current ?? found.widget, nextSeed))
    setActiveLook("")
    if (GENERATED_FORMS.includes(form)) onForm("json")
  }, [found, form, onForm])

  const handleRandomiseTooltip = useCallback(() => {
    if (!found) return
    seedCounter.current += 1
    const nextSeed = seedCounter.current * 1597334677 + found.widget.id.length * 131
    setStyledWidget((current) => randomizeWidgetTooltip(current ?? found.widget, nextSeed))
    setActiveLook("")
    if (GENERATED_FORMS.includes(form)) onForm("json")
  }, [found, form, onForm])

  const handleReset = useCallback(() => {
    setStyledWidget(null)
    setActiveLook("")
  }, [])

  const handleLook = useCallback((lookId: string) => {
    if (!found) return
    const look = STYLE_LOOKS.find((item) => item.id === lookId)
    if (!look) return
    setStyledWidget(applyStyleLook(found.widget, look))
    setActiveLook(look.id)
    if (GENERATED_FORMS.includes(form)) onForm("json")
  }, [found, form, onForm])

  const handlePatch = useCallback((patch: WidgetStylePatch) => {
    if (!found) return
    setStyledWidget((current) => applyWidgetStylePatch(current ?? found.widget, patch))
    setActiveLook("")
    if (GENERATED_FORMS.includes(form)) onForm("json")
  }, [found, form, onForm])

  const generated = GENERATED_FORMS.includes(form) && !isCustomized
  const waiting = generated && sources.status === "loading"
  const entry = effectiveFound && generated && sources.status === "ready" ? sources.sources[chartSourceKey(effectiveFound.dashboard.id, effectiveFound.widget.id)] : undefined
  const program = form === "typescript" ? entry?.typescript : form === "terraform" ? entry?.terraform : undefined
  // A form with no text for this widget shows its JSON, and says so.
  const unavailable = generated && !waiting && program === undefined
  const shown: SourceFormId = isCustomized && GENERATED_FORMS.includes(form) ? "json" : unavailable ? "json" : form
  const source = useMemo(() => {
    if (!effectiveFound) return ""
    if (waiting) return "Loading…"
    if (!isCustomized && GENERATED_FORMS.includes(shown)) return program ?? ""
    return shown === "yaml" ? stringify(effectiveFound.widget, { lineWidth: 0 }) : JSON.stringify(effectiveFound.widget, null, 2)
  }, [effectiveFound, shown, waiting, program, isCustomized])
  const shownName = SOURCE_FORMS.find(item => item.id === shown)?.name ?? "JSON"
  const formName = SOURCE_FORMS.find(item => item.id === form)?.name ?? "JSON"
  const copy = () => {
    // The clipboard can be refused (a frame, an old browser). The source is on the page to select by hand.
    const settle = (state: "done" | "failed") => { setCopied(state); window.setTimeout(() => setCopied(""), 2400) }
    if (!navigator.clipboard) { settle("failed"); return }
    navigator.clipboard.writeText(source).then(() => settle("done"), () => settle("failed"))
  }
  const layout = effectiveFound?.widget.layout
  const columns = layout?.w ?? GRID_COLUMNS
  let effectiveRows = layout?.h ?? PLACEHOLDER_ROWS
  const activeKind = activeWidget ? widgetKindId(activeWidget) : ""
  const supportsAutoHeight = activeKind === "heatmap" || activeKind === "status-grid"
  if (activeWidget) {
    if (activeKind === "traces" && activeWidget.options?.traceView === "waterfall") {
      effectiveRows = Math.max(effectiveRows, 6)
    } else if (activeKind === "status-grid") {
      const fields = activeWidget.options?.maxFields ?? 0
      const density = activeWidget.options?.cellSize ?? "compact"
      const needed = fields === 0
        ? (density === "spacious" ? 4 : density === "comfortable" ? 3 : 0)
        : fields === 1
          ? (density === "spacious" ? 6 : 5)
          : fields === 2
            ? (density === "spacious" ? 8 : 6)
            : (density === "spacious" ? 9 : 7)
      effectiveRows = Math.max(effectiveRows, needed)
    } else if (activeKind === "record-list") {
      effectiveRows = Math.max(effectiveRows, 6)
    } else if (activeKind === "kubernetes-resource-bars") {
      const maxG = Number((activeWidget.config as Record<string, unknown> | undefined)?.maxGroups ?? 8)
      const theme = activeWidget.options?.resourceLabelTheme ?? (activeWidget.config as Record<string, unknown> | undefined)?.labelTheme
      const rowPx = theme === "high-contrast" ? 46 : theme === "badge-pills" ? 44 : theme === "compact-muted" ? 32 : 40
      const minRows = Math.ceil((maxG * rowPx + 96) / 68)
      effectiveRows = Math.max(effectiveRows, Math.min(8, minRows))
    }
  }
  const tileHeightPx = supportsAutoHeight && autoHeightPx !== null ? autoHeightPx : rowsToPixels(effectiveRows)
  const footprint = {
    "--tile-share": columns / GRID_COLUMNS,
    "--tile-width": `${Math.round(columns * columnWidth(REFERENCE_CANVAS) + (columns - 1) * STANDARD_GRID.gapX)}px`,
    "--tile-height": `${tileHeightPx}px`,
  } as CSSProperties
  return (
    <div>
      {activeWidget && (
        <StyleStudio
          widget={activeWidget}
          baseWidget={found?.widget}
          workspace={workspace}
          end={end}
          isCustomized={isCustomized}
          activeLook={activeLook}
          onRandomise={handleRandomise}
          onRandomiseTooltip={handleRandomiseTooltip}
          onReset={handleReset}
          onLook={handleLook}
          onPatch={handlePatch}
        />
      )}
      <figure className={css.specimen} style={footprint}>
        <MountWhenNear className={css.preview} active={active}>
          {!workspace ? <p className={css.loading} role="status">Loading the example…</p>
            : !effectiveFound ? <p className={css.loading}>This example is no longer in the library.</p>
            : <SpecimenTile workspace={workspace} found={effectiveFound} end={end} onIdealHeight={supportsAutoHeight ? setAutoHeightPx : undefined} />}
        </MountWhenNear>
        {effectiveFound && (
          // Beside the preview when the pane has room for both, and under it when it does not.
          <figcaption className={css.source}>
            <p>From <PageLink href={exampleHref(effectiveFound.dashboard.id)}>{effectiveFound.dashboard.title}</PageLink></p>
            <div className={css.sourceHead}>
              <strong>
                <SourceFormIcon form={shown} />
                {isCustomized ? `${shownName} · styled` : `Widget ${shownName}`}
              </strong>
              <SourceFormSwitch value={form} onChange={onForm} />
              <button type="button" onClick={copy} disabled={waiting}>
                {copied === "done" ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}
                {copied === "done" ? "Copied" : copied === "failed" ? "Select it below" : "Copy"}
              </button>
            </div>
            {unavailable && <p className={css.unavailable} role="note">{unavailableReason(form, sources, formName)}</p>}
            <pre tabIndex={0} aria-label={`${effectiveFound.widget.title}: widget ${shownName}`}>{source}</pre>
          </figcaption>
        )}
      </figure>
    </div>
  )
}

function StyleStudio({
  widget,
  baseWidget,
  workspace,
  end,
  isCustomized,
  activeLook,
  onRandomise,
  onRandomiseTooltip,
  onReset,
  onLook,
  onPatch,
}: {
  widget: Widget
  baseWidget?: Widget
  workspace?: RepositoryWorkspace
  end: number
  isCustomized: boolean
  activeLook: string
  onRandomise: () => void
  onRandomiseTooltip: () => void
  onReset: () => void
  onLook: (lookId: string) => void
  onPatch: (patch: WidgetStylePatch) => void
}) {
  const options = widget.options ?? {}
  const cfg = (widget.config && typeof widget.config === "object" && !Array.isArray(widget.config)
    ? widget.config
    : {}) as Record<string, unknown>
  const baseCfg = (baseWidget?.config && typeof baseWidget.config === "object" && !Array.isArray(baseWidget.config)
    ? baseWidget.config
    : cfg) as Record<string, unknown>
  const palette: SeriesPaletteName = options.palette ?? "paprika"
  const summary = describeWidgetStyle(widget)
  const kind = widgetKindId(widget)

  const isLineArea =
    kind === "timeseries" ||
    kind === "stacked-timeseries" ||
    kind === "directional-traffic" ||
    kind === "records-line" ||
    kind === "small-multiples"
  const isBar = kind === "bar" || kind === "records-bar"
  const isPie = kind === "pie"
  const isStat = kind === "stat"
  const isTable = kind === "table"
  const isHeatmap = kind === "heatmap"
  const isStatusGrid = kind === "status-grid"
  const isGauge = kind === "threshold-gauge"
  const isSlo = kind === "slo-summary"
  const isTraces = kind === "traces"
  const isDistHeatmap = kind === "distribution-heatmap"
  const isMap = kind === "connection-map"
  const isHexmap = kind === "geo-heatmap"
  const isPipeline = kind === "pipeline-topology"
  const isRecordTable = kind === "record-table"
  const isRecordList = kind === "record-list"
  const isTreemap = kind === "record-treemap"
  const isMatrix = kind === "record-matrix"
  const isIncidentCalendar = kind === "incident-calendar"
  const isK8sPlacement = kind === "kubernetes-placement"
  const isK8sBars = kind === "kubernetes-resource-bars"
  const isK8sThrottle = kind === "kubernetes-throttle-matrix"
  const isK8sTrend = kind === "kubernetes-resource-trend"
  const isK8s = kind.startsWith("kubernetes-")
  const isScatter = kind === "scatter-quadrant"
  const isHistogram = kind === "histogram"
  const isBoxPlot = kind === "box-plot"
  const isLockTree = kind === "lock-tree"
  const isStreamgraph = kind === "streamgraph"
  const isSmallMultiples = kind === "small-multiples"
  const isStatusHistory = kind === "status-history"
  const tooltipPresets = availableTooltipPresets(widget)
  const canTooltipSubChart = tooltipPresets.length > 0
  const activeTooltipPreset = inferTooltipPresetId(options.tooltipView)
  const isStatusItem =
    isHeatmap ||
    isStatusGrid ||
    isGauge ||
    isTable ||
    isStat ||
    isStatusHistory ||
    kind === "uptime-calendar" ||
    kind === "uptime-timeline" ||
    isIncidentCalendar

  // Discover available numeric columns on record-treemap fixtures so users can switch sizing/color dimensions.
  const [discoveredTreemapColumns, setTreemapColumns] = useState<{ key: string; label: string }[]>([])
  const discoverTreemapColumns = isTreemap && Boolean(workspace) && Boolean(widget.query)
  const treemapColumns = discoverTreemapColumns ? discoveredTreemapColumns : []
  useEffect(() => {
    if (!isTreemap || !workspace || !widget.query) return
    let active = true
    const controller = new AbortController()
    workspace
      .repositoryWorkspaceQuery(
        {
          providerId: widget.providerId || "sample-records",
          kind: "records",
          query: widget.query,
          start: end - 3_600_000,
          end,
          step: 60,
        },
        controller.signal,
      )
      .then((res) => {
        if (!active) return
        const cols = (res.records?.columns ?? [])
          .filter((col) => col.type === "number")
          .map((col) => ({ key: col.key, label: col.label ?? col.key }))
        setTreemapColumns(cols)
      })
      .catch(() => {
        if (active) setTreemapColumns([])
      })
    return () => {
      active = false
      controller.abort()
    }
  }, [isTreemap, workspace, widget.providerId, widget.query, end])

  // Discover available groupBy labels on kubernetes-resource-bars fixtures (e.g. service/tier/team/region or pod/deployment/node).
  const [discoveredK8sGroupLabels, setK8sGroupLabels] = useState<string[]>([])
  const discoverK8sGroupLabels = isK8sBars && Boolean(workspace) && Boolean(widget.query)
  const k8sGroupLabels = discoverK8sGroupLabels ? discoveredK8sGroupLabels : []
  useEffect(() => {
    if (!isK8sBars || !workspace || !widget.query) return
    let active = true
    const controller = new AbortController()
    const resolvedQuery = widget.query.replace(/\{\{\s*namespace\s*\}\}/g, '"payments"').replace(/\{\{\s*deployment\s*\}\}/g, '"payments-api"')
    workspace
      .repositoryWorkspaceQuery(
        {
          providerId: widget.providerId || "example-prometheus",
          kind: "metrics",
          query: resolvedQuery,
          start: end - 3_600,
          end,
          step: 60,
        },
        controller.signal,
      )
      .then((res) => {
        if (!active) return
        const keys = new Set<string>()
        for (const s of res.series ?? []) {
          for (const [k, v] of Object.entries(s.labels ?? {})) {
            if (k !== "signal" && k !== "__name__" && v) keys.add(k)
          }
        }
        const priority = ["service", "pod", "deployment", "node", "namespace", "tier", "team", "region", "zone"]
        const sorted = [...keys].sort((a, b) => {
          const ai = priority.indexOf(a)
          const bi = priority.indexOf(b)
          if (ai !== -1 || bi !== -1) return (ai === -1 ? 999 : ai) - (bi === -1 ? 999 : bi)
          return a.localeCompare(b)
        })
        setK8sGroupLabels(sorted)
      })
      .catch(() => {
        if (active) setK8sGroupLabels([])
      })
    return () => {
      active = false
      controller.abort()
    }
  }, [isK8sBars, workspace, widget.providerId, widget.query, end])

  const showPalette =
    isLineArea ||
    isBar ||
    isPie ||
    isStat ||
    isTraces ||
    isMap ||
    isPipeline ||
    isRecordTable ||
    isRecordList ||
    isTreemap ||
    isMatrix ||
    (isK8s && !isK8sThrottle) ||
    (!isSlo && !isDistHeatmap && !isHexmap && !isStatusGrid && !isGauge && !isStatusItem && !isK8sThrottle)

  const showThresholdScheme =
    isStatusItem ||
    isDistHeatmap ||
    isMap ||
    isHexmap ||
    isPipeline ||
    isTraces ||
    isRecordTable ||
    isRecordList ||
    isTreemap ||
    isMatrix ||
    isScatter ||
    isHistogram ||
    isBoxPlot ||
    isLockTree

  const activeThresholdSchemeId = useMemo(() => {
    const firstColor = options.thresholds?.[0]?.color?.toLowerCase()
    const lastColor = options.thresholds?.[options.thresholds.length - 1]?.color?.toLowerCase()
    if (!firstColor) return ""
    return (
      THRESHOLD_COLOR_SCHEMES.find(
        (s) =>
          s.ok.toLowerCase() === firstColor ||
          s.critical.toLowerCase() === firstColor ||
          s.critical.toLowerCase() === lastColor,
      )?.id ?? ""
    )
  }, [options.thresholds])

  const activeSloPresetId = useMemo(() => {
    const ok = options.sloColors?.ok?.toLowerCase()
    if (!ok) return ""
    return SLO_COLOR_PRESETS.find((p) => p.colors.ok.toLowerCase() === ok)?.id ?? ""
  }, [options.sloColors])

  const hasRefLines = Boolean(options.referenceLines && options.referenceLines.length > 0)
  const [traceIconsOpen, setTraceIconsOpen] = useState(false)
  const traceRuleCount = options.traceIcons?.length ?? 0

  return (
    <div className={css.styleStudio} data-testid="chart-style-studio" aria-label="Style studio">
      <div className={css.styleStudioTop}>
        <div className="inline-flex items-center gap-1.5">
          <button
            type="button"
            className={css.randomiseButton}
            data-testid="randomise-style"
            onClick={onRandomise}
          >
            <Shuffle size={13} aria-hidden="true" />
            Randomise style
          </button>
          {canTooltipSubChart && (
            <button
              type="button"
              className={css.randomiseTooltipButton}
              data-testid="randomise-tooltip"
              title="Randomise floating tooltip sub-chart & placement"
              onClick={onRandomiseTooltip}
            >
              <MessageSquareCode size={13} aria-hidden="true" />
              Randomise tooltip
            </button>
          )}
          {isCustomized && (
            <button
              type="button"
              className={css.resetStyleButton}
              data-testid="reset-style"
              onClick={onReset}
            >
              <RotateCcw size={12} aria-hidden="true" />
              Reset
            </button>
          )}
        </div>
        <div className={css.styleLooks} role="group" aria-label="Style presets">
          <span className={css.styleLooksLabel}>
            <Sparkles size={11} aria-hidden="true" />
            Looks
          </span>
          {STYLE_LOOKS.map((look) => {
            const lookPalette = look.patch.palette ?? "paprika"
            return (
              <button
                key={look.id}
                type="button"
                className={css.styleLookButton}
                data-active={activeLook === look.id ? "true" : undefined}
                title={look.summary}
                onClick={() => onLook(look.id)}
              >
                <span className={css.paletteSwatches} aria-hidden="true">
                  <i style={{ background: seriesHex(0, "light", lookPalette) }} />
                  <i style={{ background: seriesHex(1, "light", lookPalette) }} />
                  <i style={{ background: seriesHex(2, "light", lookPalette) }} />
                </span>
                {look.label}
              </button>
            )
          })}
        </div>
      </div>

      <div className={css.styleControls}>
        {showPalette && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Palette</span>
            <GammaSelect
              size="sm"
              aria-label="Chart palette"
              value={palette}
              onValueChange={(value) => {
                const nextPalette = value as SeriesPaletteName
                onPatch({
                  palette: nextPalette,
                  ...(isStat ? { color: seriesHex(0, "light", nextPalette) } : {}),
                })
              }}
              options={PALETTE_OPTIONS.map((item) => ({ value: item.value, label: item.label }))}
            />
          </span>
        )}

        {isLineArea && (
          <>
            {(kind === "timeseries" || kind === "records-line" || kind === "small-multiples") && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Fill</span>
                <span className={css.styleSegment} role="group" aria-label="Series display">
                  {(["line", "area"] as const).map((mode) => (
                    <button
                      key={mode}
                      type="button"
                      aria-pressed={(options.display ?? "line") === mode}
                      onClick={() =>
                        onPatch({
                          display: mode,
                          ...(mode === "area" ? { fillOpacity: options.fillOpacity ?? 0.22 } : {}),
                        })
                      }
                    >
                      {mode === "line" ? "Line" : "Area"}
                    </button>
                  ))}
                </span>
              </span>
            )}

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Curve</span>
              <span className={css.styleSegment} role="group" aria-label="Line curve">
                {(["linear", "monotone", "step"] as readonly CurveOption[]).map((curve) => (
                  <button
                    key={curve}
                    type="button"
                    aria-pressed={(options.curve ?? "linear") === curve}
                    onClick={() => onPatch({ curve })}
                  >
                    {curve === "linear" ? "Linear" : curve === "monotone" ? "Smooth" : "Step"}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Grid</span>
              <span className={css.styleSegment} role="group" aria-label="Grid line style">
                {(["solid", "dashed", "dotted"] as readonly GridStyleOption[]).map((gridStyle) => (
                  <button
                    key={gridStyle}
                    type="button"
                    aria-pressed={(options.gridStyle ?? "solid") === gridStyle}
                    onClick={() => onPatch({ showGrid: true, gridStyle })}
                  >
                    {gridStyle[0].toUpperCase() + gridStyle.slice(1)}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={hasRefLines}
              onClick={() =>
                onPatch({
                  referenceLines: hasRefLines ? null : buildStaticReferenceLines(widget, THRESHOLD_COLOR_SCHEMES[0]),
                })
              }
            >
              Threshold lines
            </button>

            {(kind === "timeseries" || kind === "records-line") && (
              <button
                type="button"
                className={css.styleToggle}
                aria-pressed={Boolean(options.showPoints)}
                onClick={() => onPatch({ showPoints: !options.showPoints })}
              >
                Points
              </button>
            )}
            {kind === "timeseries" && (
              <button
                type="button"
                className={css.styleToggle}
                aria-pressed={Boolean(options.legendStats)}
                onClick={() => onPatch({ showLegend: true, legendStats: !options.legendStats })}
              >
                Legend stats
              </button>
            )}
          </>
        )}

        {isBar && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Layout</span>
              <span className={css.styleSegment} role="group" aria-label="Bar layout">
                <button
                  type="button"
                  aria-pressed={!options.stacked}
                  onClick={() => onPatch({ stacked: false })}
                >
                  Unstacked
                </button>
                <button
                  type="button"
                  aria-pressed={Boolean(options.stacked)}
                  onClick={() => onPatch({ stacked: true })}
                >
                  Stacked
                </button>
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Gap</span>
              <span className={css.styleSegment} role="group" aria-label="Bar separation">
                {([
                  [0.06, "Tight"],
                  [0.2, "Medium"],
                  [0.42, "Wide"],
                ] as const).map(([gap, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.barGap ?? 0.2) - gap) < 0.06}
                    onClick={() => onPatch({ barGap: gap })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Corners</span>
              <span className={css.styleSegment} role="group" aria-label="Bar corner radius">
                {[0, 3, 6, 9].map((radius) => (
                  <button
                    key={radius}
                    type="button"
                    aria-pressed={(options.barRadius ?? 3) === radius}
                    onClick={() => onPatch({ barRadius: radius })}
                  >
                    {radius === 0 ? "Sharp" : `${radius}px`}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Grid</span>
              <span className={css.styleSegment} role="group" aria-label="Grid line style">
                {(["solid", "dashed", "dotted"] as readonly GridStyleOption[]).map((gridStyle) => (
                  <button
                    key={gridStyle}
                    type="button"
                    aria-pressed={(options.gridStyle ?? "solid") === gridStyle}
                    onClick={() => onPatch({ showGrid: true, gridStyle })}
                  >
                    {gridStyle[0].toUpperCase() + gridStyle.slice(1)}
                  </button>
                ))}
              </span>
            </span>

            {kind === "records-bar" && (
              <button
                type="button"
                className={css.styleToggle}
                aria-pressed={hasRefLines}
                onClick={() =>
                  onPatch({
                    referenceLines: hasRefLines ? null : buildStaticReferenceLines(widget, THRESHOLD_COLOR_SCHEMES[0]),
                  })
                }
              >
                Threshold lines
              </button>
            )}
          </>
        )}

        {isPie && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Shape</span>
              <span className={css.styleSegment} role="group" aria-label="Pie shape">
                <button
                  type="button"
                  aria-pressed={!cfg.donut}
                  onClick={() => onPatch({ configPatch: { donut: false } })}
                >
                  Pie
                </button>
                <button
                  type="button"
                  aria-pressed={Boolean(cfg.donut)}
                  onClick={() => onPatch({ configPatch: { donut: true } })}
                >
                  Donut
                </button>
              </span>
            </span>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.pieHoverRaise !== false}
              onClick={() => onPatch({ pieHoverRaise: options.pieHoverRaise === false })}
            >
              Hover raise
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.pieCallout !== false}
              onClick={() => onPatch({ pieCallout: options.pieCallout === false })}
            >
              Outside callout
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showTooltip !== false}
              onClick={() => onPatch({ showTooltip: options.showTooltip === false })}
            >
              Tooltip
            </button>
          </>
        )}

        {isStat && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Sparkline</span>
              <span className={css.styleSegment} role="group" aria-label="Sparkline placement">
                <button
                  type="button"
                  aria-pressed={options.showSparkline !== false && (options.sparklinePlacement ?? "side") === "background"}
                  onClick={() => onPatch({ showSparkline: true, sparklinePlacement: "background" })}
                >
                  Behind
                </button>
                <button
                  type="button"
                  aria-pressed={options.showSparkline !== false && (options.sparklinePlacement ?? "side") === "side"}
                  onClick={() => onPatch({ showSparkline: true, sparklinePlacement: "side" })}
                >
                  Next to
                </button>
                <button
                  type="button"
                  aria-pressed={options.showSparkline === false}
                  onClick={() => onPatch({ showSparkline: false })}
                >
                  Off
                </button>
              </span>
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Tone</span>
              <span className={css.styleSegment} role="group" aria-label="Stat card tone">
                {([
                  ["surface", "Surface"],
                  ["subtle-fill", "Subtle fill"],
                  ["accent", "Solid fill"],
                ] as readonly [StatToneOption, string][]).map(([tone, label]) => (
                  <button
                    key={tone}
                    type="button"
                    aria-pressed={(options.statTone ?? "surface") === tone}
                    onClick={() => onPatch({ statTone: tone })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Label</span>
              <span className={css.styleSegment} role="group" aria-label="Stat label position">
                {([
                  ["top-left", "Top left"],
                  ["top-right", "Top right"],
                ] as const).map(([pos, label]) => (
                  <button
                    key={pos}
                    type="button"
                    aria-pressed={(options.statLabelPosition ?? "top-left") === pos}
                    onClick={() => onPatch({ statLabelPosition: pos })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
          </>
        )}

        {isTable && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Cells</span>
            <span className={css.styleSegment} role="group" aria-label="Table cell display">
              {([
                ["gauge", "Basic"],
                ["gradient-gauge", "Gradient"],
                ["lcd-gauge", "LCD"],
                ["color-bg", "Color bg"],
                ["plain", "Plain"],
              ] as readonly [TableDisplayOption, string][]).map(([mode, label]) => (
                <button
                  key={mode}
                  type="button"
                  aria-pressed={(options.tableDisplay ?? "plain") === mode}
                  onClick={() =>
                    onPatch({
                      tableDisplay: mode,
                      ...(mode !== "plain" && !options.thresholds?.length
                        ? { thresholds: buildThresholdsForScheme(widget, THRESHOLD_COLOR_SCHEMES[0]) }
                        : {}),
                    })
                  }
                >
                  {label}
                </button>
              ))}
            </span>
          </span>
        )}

        {isRecordTable && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Sparkline</span>
              <span className={css.styleSegment} role="group" aria-label="Record table sparkline style">
                {([
                  ["line", "Line"],
                  ["area", "Area"],
                  ["smooth-area", "Smooth"],
                ] as readonly [RecordSparklineStyleOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordSparklineStyle ?? "line") === mode}
                    onClick={() => onPatch({ recordSparklineStyle: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Gauge</span>
              <span className={css.styleSegment} role="group" aria-label="Record table bar gauge mode">
                {([
                  ["basic", "Basic"],
                  ["gradient", "Gradient"],
                  ["lcd", "LCD"],
                  ["segments", "Segments"],
                ] as readonly [RecordGaugeModeOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordGaugeMode ?? "basic") === mode}
                    onClick={() =>
                      onPatch({
                        recordGaugeMode: mode,
                        ...(!options.thresholds?.length
                          ? { thresholds: buildThresholdsForScheme(widget, THRESHOLD_COLOR_SCHEMES[0]) }
                          : {}),
                      })
                    }
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Status</span>
              <span className={css.styleSegment} role="group" aria-label="Record table status style">
                {([
                  ["pill", "Badge"],
                  ["solid", "Solid"],
                  ["dot", "Dot"],
                  ["subtle", "Subtle"],
                ] as readonly [RecordStatusStyleOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordStatusStyle ?? "pill") === mode}
                    onClick={() => onPatch({ recordStatusStyle: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
          </>
        )}

        {isRecordList && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Layout</span>
              <span className={css.styleSegment} role="group" aria-label="Record card layout">
                {([
                  ["editorial", "Editorial"],
                  ["grid", "Grid"],
                  ["compact", "Compact"],
                  ["featured", "Featured"],
                ] as readonly [RecordCardStyleOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordCardStyle ?? "editorial") === mode}
                    onClick={() => onPatch({ recordCardStyle: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Visuals</span>
              <span className={css.styleSegment} role="group" aria-label="Record card visuals">
                {([
                  ["auto", "Auto"],
                  ["emoji", "Emoji"],
                  ["icon", "Icons"],
                  ["image", "Banner"],
                  ["none", "None"],
                ] as readonly [RecordCardMediaOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.recordCardMedia ?? "auto") === mode}
                    onClick={() => onPatch({ recordCardMedia: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
          </>
        )}

        {isTreemap && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Scale</span>
              <span className={css.styleSegment} role="group" aria-label="Treemap area scale">
                {([
                  ["value", "Linear"],
                  ["sqrt", "Sqrt"],
                  ["log", "Log"],
                  ["equal", "Equal"],
                ] as readonly [TreemapSizeByOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.treemapSizeBy ?? "value") === mode}
                    onClick={() => onPatch({ treemapSizeBy: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            {treemapColumns.length > 1 && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Size by</span>
                <GammaSelect
                  size="sm"
                  aria-label="Treemap sizing column"
                  value={String(cfg.value ?? treemapColumns[0].key)}
                  onValueChange={(value) => onPatch({ configPatch: { value } })}
                  options={treemapColumns.map((col) => ({ value: col.key, label: col.label }))}
                />
              </span>
            )}

            {typeof baseCfg.group === "string" && baseCfg.group.length > 0 && (
              <button
                type="button"
                className={css.styleToggle}
                aria-pressed={Boolean(cfg.group)}
                onClick={() => onPatch({ configPatch: { group: cfg.group ? "" : baseCfg.group } })}
              >
                Group tiles
              </button>
            )}
          </>
        )}

        {(isTable || isHeatmap || isStatusGrid || isRecordTable || isMatrix) && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Cell size</span>
            <span className={css.styleSegment} role="group" aria-label="Cell density">
              {([
                ["compact", "Compact"],
                ["comfortable", "Medium"],
                ["spacious", "Spacious"],
              ] as readonly [CellSizeOption, string][]).map(([size, label]) => (
                <button
                  key={size}
                  type="button"
                  aria-pressed={(options.cellSize ?? (isStatusGrid ? "compact" : "comfortable")) === size}
                  onClick={() => onPatch({ cellSize: size })}
                >
                  {label}
                </button>
              ))}
            </span>
          </span>
        )}

        {isStatusGrid && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Fields</span>
            <span className={css.styleSegment} role="group" aria-label="Fields per monitor cell">
              {([
                [0, "Dots"],
                [1, "Name"],
                [2, "+Value"],
                [3, "Full"],
              ] as const).map(([count, label]) => (
                <button
                  key={count}
                  type="button"
                  aria-pressed={(options.maxFields ?? 0) === count}
                  onClick={() => onPatch({ maxFields: count })}
                >
                  {label}
                </button>
              ))}
            </span>
          </span>
        )}

        {(isTable || isHeatmap) && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>X text</span>
              <input
                type="text"
                className={css.styleTextInput}
                aria-label="X axis label"
                placeholder="Reading…"
                value={options.xAxisLabel ?? ""}
                onChange={(event) => onPatch({ xAxisLabel: event.target.value })}
              />
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Y text</span>
              <input
                type="text"
                className={css.styleTextInput}
                aria-label="Y axis label"
                placeholder="Series…"
                value={options.yAxisLabel ?? ""}
                onChange={(event) => onPatch({ yAxisLabel: event.target.value })}
              />
            </span>
          </>
        )}

        {isGauge && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Display</span>
              <span className={css.styleSegment} role="group" aria-label="Gauge display">
                {(["linear", "segmented", "radial"] as const).map((mode) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(cfg.display ?? "linear") === mode}
                    onClick={() => onPatch({ configPatch: { display: mode } })}
                  >
                    {mode[0].toUpperCase() + mode.slice(1)}
                  </button>
                ))}
              </span>
            </span>
            {cfg.display === "segmented" && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Segments</span>
                <span className={css.styleSegment} role="group" aria-label="Segment count">
                  {[12, 20, 28, 36].map((seg) => (
                    <button
                      key={seg}
                      type="button"
                      aria-pressed={(cfg.segments ?? 24) === seg}
                      onClick={() => onPatch({ configPatch: { segments: seg } })}
                    >
                      {seg}
                    </button>
                  ))}
                </span>
              </span>
            )}
          </>
        )}

        {isSlo && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>SLO colors</span>
            <span className={css.schemeList} role="group" aria-label="SLO color scheme">
              {SLO_COLOR_PRESETS.map((preset) => (
                <button
                  key={preset.id}
                  type="button"
                  className={css.styleLookButton}
                  data-active={activeSloPresetId === preset.id ? "true" : undefined}
                  onClick={() => onPatch({ sloColors: { ...preset.colors } })}
                >
                  <span className={css.paletteSwatches} aria-hidden="true">
                    <i style={{ background: preset.colors.ok }} />
                    <i style={{ background: preset.colors.warning }} />
                    <i style={{ background: preset.colors.critical }} />
                  </span>
                  {preset.label}
                </button>
              ))}
            </span>
          </span>
        )}

        {isTraces && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>View</span>
              <span className={css.styleSegment} role="group" aria-label="Trace view">
                {([
                  ["list", "List"],
                  ["waterfall", "Waterfall"],
                ] as readonly [TraceViewOption, string][]).map(([view, label]) => (
                  <button
                    key={view}
                    type="button"
                    aria-pressed={(options.traceView ?? "list") === view}
                    onClick={() => onPatch({ traceView: view })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Color by</span>
              <span className={css.styleSegment} role="group" aria-label="Trace coloring">
                {([
                  ["service", "Service"],
                  ["status", "Status"],
                  ["duration", "Duration"],
                ] as readonly [TraceColorModeOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.traceColorMode ?? "service") === mode}
                    onClick={() =>
                      onPatch({
                        traceColorMode: mode,
                        ...(mode === "duration" && !options.thresholds?.length
                          ? { thresholds: buildThresholdsForScheme(widget, THRESHOLD_COLOR_SCHEMES[0]) }
                          : {}),
                      })
                    }
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Icons</span>
              <span className={css.styleSegment} role="group" aria-label="Trace icon mode">
                {([
                  ["auto", "Auto"],
                  ["icons", "Icons"],
                  ["favicons", "Favicons"],
                  ["emoji", "Emoji"],
                  ["none", "Off"],
                ] as readonly [TraceIconModeOption, string][]).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.traceIconMode ?? "auto") === mode}
                    onClick={() => onPatch({ traceIconMode: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>
            <button
              type="button"
              className={css.styleToggle}
              aria-expanded={traceIconsOpen}
              aria-pressed={traceIconsOpen || traceRuleCount > 0}
              data-testid="configure-trace-favicons"
              onClick={() => setTraceIconsOpen((prev) => !prev)}
            >
              <ImageIcon size={12} aria-hidden="true" />
              {traceRuleCount > 0 ? `Favicons & rules (${traceRuleCount})` : "Configure favicons"}
            </button>
          </>
        )}

        {(isDistHeatmap || isHexmap || isTreemap || isMatrix || isIncidentCalendar || isK8sThrottle) && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Ramp</span>
            <GammaSelect
              size="sm"
              aria-label="Density color ramp"
              value={options.colorRamp ?? "paprika"}
              onValueChange={(value) =>
                onPatch({
                  colorRamp: value as ColorRampName,
                  thresholds: null,
                  ...(isIncidentCalendar ? { configPatch: { colorMode: "intensity" } } : {}),
                })
              }
              options={COLOR_RAMP_OPTIONS.map((item) => ({ value: item.value, label: item.label }))}
            />
          </span>
        )}

        {isDistHeatmap && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Scale</span>
            <span className={css.styleSegment} role="group" aria-label="Density scale">
              {(["linear", "logarithmic"] as const).map((scale) => (
                <button
                  key={scale}
                  type="button"
                  aria-pressed={(cfg.colorScale ?? "linear") === scale}
                  onClick={() => onPatch({ configPatch: { colorScale: scale } })}
                >
                  {scale === "linear" ? "Linear" : "Log"}
                </button>
              ))}
            </span>
          </span>
        )}

        {(isMap || isHexmap) && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Region</span>
              <GammaSelect
                size="sm"
                aria-label="Map region zoom"
                value={options.mapRegion ?? "global"}
                onValueChange={(value) =>
                  onPatch({
                    mapRegion: value as MapRegionOption,
                    ...(isHexmap && cfg.mode === "grid" ? { configPatch: { mode: "map" } } : {}),
                  })
                }
                options={MAP_REGION_OPTIONS.map((item) => ({ value: item.id, label: item.label }))}
              />
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Map style</span>
              <span className={css.styleSegment} role="group" aria-label="Map cartographic style">
                {([
                  ["editorial", "Editorial"],
                  ["radar", "Radar"],
                  ["topo", "Topo"],
                  ["minimal", "Minimal"],
                ] as readonly [MapStyleOption, string][]).map(([ms, label]) => (
                  <button
                    key={ms}
                    type="button"
                    aria-pressed={(options.mapStyle ?? "editorial") === ms}
                    onClick={() => onPatch({ mapStyle: ms })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.mapZoomEnabled !== false}
              onClick={() => onPatch({ mapZoomEnabled: options.mapZoomEnabled === false })}
            >
              Zoom &amp; pan
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.mapShowCountryBorders !== false}
              onClick={() => onPatch({ mapShowCountryBorders: options.mapShowCountryBorders === false })}
            >
              Countries
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.mapShowStateBorders === true}
              onClick={() => onPatch({ mapShowStateBorders: options.mapShowStateBorders !== true })}
            >
              States
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.mapShowLabels === true}
              onClick={() => onPatch({ mapShowLabels: options.mapShowLabels !== true })}
            >
              Labels
            </button>
          </>
        )}

        {isMap && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Mode</span>
              <span className={css.styleSegment} role="group" aria-label="Map display mode">
                <button
                  type="button"
                  aria-pressed={cfg.display !== "density"}
                  onClick={() => onPatch({ configPatch: { display: "markers" } })}
                >
                  Markers
                </button>
                <button
                  type="button"
                  aria-pressed={cfg.display === "density"}
                  onClick={() => onPatch({ configPatch: { display: "density" } })}
                >
                  Density
                </button>
              </span>
            </span>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showGrid !== false}
              onClick={() => onPatch({ configPatch: { showGrid: cfg.showGrid === false } })}
            >
              Grid
            </button>
          </>
        )}

        {isHexmap && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Layout</span>
              <span className={css.styleSegment} role="group" aria-label="Hexmap layout">
                <button
                  type="button"
                  aria-pressed={(cfg.mode ?? "map") === "map"}
                  onClick={() => onPatch({ configPatch: { mode: "map" } })}
                >
                  World map
                </button>
                <button
                  type="button"
                  aria-pressed={cfg.mode === "grid"}
                  onClick={() => onPatch({ configPatch: { mode: "grid" } })}
                >
                  Honeycomb
                </button>
              </span>
            </span>
            {(cfg.mode ?? "map") === "map" && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Hex size</span>
                <span className={css.styleSegment} role="group" aria-label="Hexagon radius">
                  {[12, 16, 22, 28].map((r) => (
                    <button
                      key={r}
                      type="button"
                      aria-pressed={(cfg.radius ?? 18) === r}
                      onClick={() => onPatch({ configPatch: { radius: r } })}
                    >
                      {r}px
                    </button>
                  ))}
                </span>
              </span>
            )}
          </>
        )}

        {isPipeline && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Style</span>
            <span className={css.styleSegment} role="group" aria-label="Pipeline diagram style">
              {([
                ["editorial", "Editorial"],
                ["flow", "Flow"],
                ["compact", "Compact"],
              ] as readonly [PipelineStyleOption, string][]).map(([ps, label]) => (
                <button
                  key={ps}
                  type="button"
                  aria-pressed={(options.pipelineStyle ?? "editorial") === ps}
                  onClick={() => onPatch({ pipelineStyle: ps })}
                >
                  {label}
                </button>
              ))}
            </span>
          </span>
        )}

        {isK8sPlacement && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Size by</span>
              <span className={css.styleSegment} role="group" aria-label="Placement sizing resource">
                {(["cpu", "memory"] as const).map((res) => (
                  <button
                    key={res}
                    type="button"
                    aria-pressed={(cfg.resource ?? "cpu") === res}
                    onClick={() => onPatch({ configPatch: { resource: res } })}
                  >
                    {res === "cpu" ? "CPU" : "Memory"}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Group by</span>
              <span className={css.styleSegment} role="group" aria-label="Placement grouping">
                {([
                  ["zone", "Zone"],
                  ["node", "Node"],
                  ["namespace", "Namespace"],
                  ["deployment", "Deployment"],
                ] as readonly [PlacementGroupByOption, string][]).map(([gb, label]) => (
                  <button
                    key={gb}
                    type="button"
                    aria-pressed={(cfg.groupBy ?? "zone") === gb}
                    onClick={() => onPatch({ configPatch: { groupBy: gb } })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Color by</span>
              <span className={css.styleSegment} role="group" aria-label="Placement tile color">
                {([
                  ["namespace", "Namespace"],
                  ["node", "Node"],
                  ["pod", "Pod"],
                  ["pressure", "Pressure"],
                ] as readonly [PlacementColorByOption, string][]).map(([cb, label]) => (
                  <button
                    key={cb}
                    type="button"
                    aria-pressed={(cfg.colorBy ?? "namespace") === cb}
                    onClick={() => onPatch({ configPatch: { colorBy: cb } })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showPods !== false}
              onClick={() => onPatch({ configPatch: { showPods: cfg.showPods === false } })}
            >
              Pod labels
            </button>
          </>
        )}

        {isK8sBars && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Label theme</span>
              <span className={css.styleSegment} role="group" aria-label="Resource comparison label theme">
                {RESOURCE_LABEL_THEME_OPTIONS.map((item) => {
                  const activeTheme = (options.resourceLabelTheme ?? (typeof cfg.labelTheme === "string" ? cfg.labelTheme : "editorial")) as ResourceLabelThemeOption
                  return (
                    <button
                      key={item.value}
                      type="button"
                      aria-pressed={activeTheme === item.value}
                      onClick={() =>
                        onPatch({
                          resourceLabelTheme: item.value,
                          configPatch: { labelTheme: item.value },
                        })
                      }
                    >
                      {item.label}
                    </button>
                  )
                })}
              </span>
            </span>

            {k8sGroupLabels.length > 1 && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Group by</span>
                <span className={css.styleSegment} role="group" aria-label="Resource comparison group label">
                  {k8sGroupLabels.slice(0, 5).map((labelKey) => (
                    <button
                      key={labelKey}
                      type="button"
                      aria-pressed={String(cfg.groupLabel ?? "pod") === labelKey}
                      onClick={() => onPatch({ configPatch: { groupLabel: labelKey } })}
                    >
                      {labelKey[0].toUpperCase() + labelKey.slice(1)}
                    </button>
                  ))}
                </span>
              </span>
            )}

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showLimits !== false}
              onClick={() => onPatch({ configPatch: { showLimits: cfg.showLimits === false } })}
            >
              Limits
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showValues !== false}
              onClick={() => onPatch({ configPatch: { showValues: cfg.showValues === false } })}
            >
              Values
            </button>
          </>
        )}

        {isSmallMultiples && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Columns</span>
            <span className={css.styleSegment} role="group" aria-label="Small multiples columns">
              {[2, 3, 4].map((cols) => (
                <button
                  key={cols}
                  type="button"
                  aria-pressed={Number(cfg.columns ?? 3) === cols}
                  onClick={() => onPatch({ configPatch: { columns: cols } })}
                >
                  {cols}
                </button>
              ))}
            </span>
          </span>
        )}

        {isStatusHistory && (
          <>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.segmented === true}
              onClick={() => onPatch({ configPatch: { segmented: !cfg.segmented } })}
            >
              Segmented
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showTimeAxis !== false}
              onClick={() => onPatch({ configPatch: { showTimeAxis: cfg.showTimeAxis === false } })}
            >
              Time axis
            </button>
          </>
        )}

        {isK8sTrend && (
          <>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.fill !== false}
              onClick={() => onPatch({ configPatch: { fill: cfg.fill === false } })}
            >
              Area fill
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showRequested !== false}
              onClick={() => onPatch({ configPatch: { showRequested: cfg.showRequested === false } })}
            >
              Requested
            </button>
            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showNetwork !== false}
              onClick={() => onPatch({ configPatch: { showNetwork: cfg.showNetwork === false } })}
            >
              Network
            </button>
          </>
        )}

        {isScatter && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Color mode</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter color mode">
                {([
                  ["thresholds", "Status"],
                  ["ramp", "Ramp"],
                  ["palette", "Palette"],
                ] as const).map(([mode, label]) => {
                  const activeMode = options.colorRamp
                    ? "ramp"
                    : options.seriesColorMode === "index"
                      ? "palette"
                      : "thresholds"
                  return (
                    <button
                      key={mode}
                      type="button"
                      aria-pressed={activeMode === mode}
                      onClick={() => {
                        if (mode === "ramp") {
                          onPatch({ colorRamp: options.colorRamp ?? "plasma", thresholds: null, seriesColorMode: "name" })
                        } else if (mode === "palette") {
                          onPatch({ colorRamp: null, thresholds: null, seriesColorMode: "index" })
                        } else {
                          onPatch({
                            colorRamp: null,
                            seriesColorMode: "name",
                            thresholds: options.thresholds?.length
                              ? options.thresholds
                              : buildThresholdsForScheme(widget, THRESHOLD_COLOR_SCHEMES[0]),
                          })
                        }
                      }}
                    >
                      {label}
                    </button>
                  )
                })}
              </span>
            </span>

            {options.colorRamp && (
              <span className={css.styleField}>
                <span className={css.styleFieldLabel}>Ramp</span>
                <GammaSelect
                  size="sm"
                  aria-label="Scatter color ramp"
                  value={options.colorRamp}
                  onValueChange={(next) => onPatch({ colorRamp: next as ColorRampName, thresholds: null, seriesColorMode: "name" })}
                  options={COLOR_RAMP_OPTIONS.map((item) => ({ value: item.value, label: item.label }))}
                />
              </span>
            )}

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>X scale</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter X scale">
                {(["linear", "log"] as const).map((s) => (
                  <button
                    key={s}
                    type="button"
                    aria-pressed={(cfg.xScale ?? "linear") === s}
                    onClick={() => onPatch({ configPatch: { xScale: s } })}
                  >
                    {s === "linear" ? "Linear" : "Log"}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Y scale</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter Y scale">
                {(["linear", "log"] as const).map((s) => (
                  <button
                    key={s}
                    type="button"
                    aria-pressed={(cfg.yScale ?? "linear") === s}
                    onClick={() => onPatch({ configPatch: { yScale: s } })}
                  >
                    {s === "linear" ? "Linear" : "Log"}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Fill</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter bubble opacity">
                {([
                  [0.38, "Soft"],
                  [0.62, "Mid"],
                  [0.86, "Bold"],
                ] as const).map(([op, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.fillOpacity ?? 0.62) - op) < 0.08}
                    onClick={() => onPatch({ fillOpacity: op })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Grid</span>
              <span className={css.styleSegment} role="group" aria-label="Scatter grid style">
                {([
                  ["solid", "Solid"],
                  ["dashed", "Dashed"],
                  ["dotted", "Dotted"],
                  ["off", "Off"],
                ] as const).map(([gs, label]) => (
                  <button
                    key={gs}
                    type="button"
                    aria-pressed={gs === "off" ? options.showGrid === false : options.showGrid !== false && (options.gridStyle ?? "dashed") === gs}
                    onClick={() => onPatch(gs === "off" ? { showGrid: false } : { showGrid: true, gridStyle: gs })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showLabels !== false}
              onClick={() => onPatch({ showLabels: options.showLabels === false })}
            >
              Labels
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showValues === true}
              onClick={() => onPatch({ showValues: !options.showValues })}
            >
              Values
            </button>
          </>
        )}

        {isHistogram && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Bar ramp</span>
              <GammaSelect
                size="sm"
                aria-label="Histogram bar color ramp"
                value={options.colorRamp ?? "none"}
                onValueChange={(next) => onPatch({ colorRamp: next === "none" ? null : (next as ColorRampName) })}
                options={[
                  { value: "none", label: "Palette solid" },
                  ...COLOR_RAMP_OPTIONS.map((item) => ({ value: item.value, label: item.label })),
                ]}
              />
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Corners</span>
              <span className={css.styleSegment} role="group" aria-label="Histogram bar corner radius">
                {[0, 3, 6, 9].map((r) => (
                  <button
                    key={r}
                    type="button"
                    aria-pressed={(options.barRadius ?? 4) === r}
                    onClick={() => onPatch({ barRadius: r })}
                  >
                    {r}px
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Gap</span>
              <span className={css.styleSegment} role="group" aria-label="Histogram bar gap">
                {([
                  [0.05, "Tight"],
                  [0.16, "Mid"],
                  [0.32, "Wide"],
                ] as const).map(([gap, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.barGap ?? 0.16) - gap) < 0.05}
                    onClick={() => onPatch({ barGap: gap })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showQuantiles !== false}
              onClick={() => onPatch({ configPatch: { showQuantiles: cfg.showQuantiles === false } })}
            >
              Quantiles
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={cfg.showBaseline !== false}
              onClick={() => onPatch({ configPatch: { showBaseline: cfg.showBaseline === false } })}
            >
              Baseline
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showValues === true}
              onClick={() => onPatch({ showValues: !options.showValues })}
            >
              Counts
            </button>
          </>
        )}

        {isBoxPlot && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Colors</span>
              <span className={css.styleSegment} role="group" aria-label="Box plot color mode">
                {([
                  ["name", "Status"],
                  ["index", "Palette"],
                ] as const).map(([mode, label]) => (
                  <button
                    key={mode}
                    type="button"
                    aria-pressed={(options.seriesColorMode ?? "name") === mode}
                    onClick={() => onPatch({ seriesColorMode: mode })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Fill</span>
              <span className={css.styleSegment} role="group" aria-label="Box fill opacity">
                {([
                  [0.14, "Light"],
                  [0.24, "Mid"],
                  [0.42, "Rich"],
                ] as const).map(([op, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.fillOpacity ?? 0.22) - op) < 0.06}
                    onClick={() => onPatch({ fillOpacity: op })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showPoints !== false}
              onClick={() => onPatch({ showPoints: options.showPoints === false })}
            >
              Outliers
            </button>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showValues === true}
              onClick={() => onPatch({ showValues: !options.showValues })}
            >
              Median labels
            </button>
          </>
        )}

        {isLockTree && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Cards</span>
              <span className={css.styleSegment} role="group" aria-label="Lock tree card style">
                {(["editorial", "flow", "compact"] as readonly PipelineStyleOption[]).map((ps) => (
                  <button
                    key={ps}
                    type="button"
                    aria-pressed={(options.pipelineStyle ?? "editorial") === ps}
                    onClick={() => onPatch({ pipelineStyle: ps })}
                  >
                    {ps[0].toUpperCase() + ps.slice(1)}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Links</span>
              <span className={css.styleSegment} role="group" aria-label="Lock tree link curve">
                {([
                  ["monotone", "Smooth"],
                  ["step", "Elbow"],
                  ["linear", "Straight"],
                ] as readonly [CurveOption, string][]).map(([c, label]) => (
                  <button
                    key={c}
                    type="button"
                    aria-pressed={(options.curve ?? "monotone") === c}
                    onClick={() => onPatch({ curve: c })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showGrid === true}
              onClick={() => onPatch({ showGrid: !options.showGrid })}
            >
              Depth guides
            </button>
          </>
        )}

        {isStreamgraph && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Layout</span>
              <span className={css.styleSegment} role="group" aria-label="Streamgraph layout offset">
                {([
                  ["silhouette", "Silhouette"],
                  ["wiggle", "Wiggle"],
                  ["expand", "100%"],
                ] as const).map(([offset, label]) => (
                  <button
                    key={offset}
                    type="button"
                    aria-pressed={(cfg.offset ?? "silhouette") === offset}
                    onClick={() => onPatch({ configPatch: { offset } })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Opacity</span>
              <span className={css.styleSegment} role="group" aria-label="Streamgraph layer opacity">
                {([
                  [0.68, "Soft"],
                  [0.82, "Mid"],
                  [0.95, "Solid"],
                ] as const).map(([op, label]) => (
                  <button
                    key={label}
                    type="button"
                    aria-pressed={Math.abs((options.fillOpacity ?? 0.82) - op) < 0.06}
                    onClick={() => onPatch({ fillOpacity: op })}
                  >
                    {label}
                  </button>
                ))}
              </span>
            </span>

            <button
              type="button"
              className={css.styleToggle}
              aria-pressed={options.showLegend !== false}
              onClick={() => onPatch({ showLegend: options.showLegend === false })}
            >
              Legend
            </button>
          </>
        )}

        {canTooltipSubChart && (
          <>
            <span className={css.styleField}>
              <span className={css.styleFieldLabel}>Tooltip</span>
              <GammaSelect
                size="sm"
                aria-label="Tooltip sub-chart"
                value={activeTooltipPreset}
                onValueChange={(next) => {
                  const presetId = next as TooltipPresetId
                  const nextView = buildTooltipViewPreset(widget, presetId, {
                    palette,
                    height: (options.tooltipView?.height as TooltipHeightOption | undefined) ?? 120,
                    showGrid: options.tooltipView?.showGrid ?? true,
                    showAxis: options.tooltipView?.showAxis ?? true,
                  })
                  onPatch({
                    showTooltip: true,
                    tooltipView: nextView,
                  })
                }}
                options={tooltipPresets.map((item) => ({ value: item.id, label: item.label }))}
              />
            </span>

            {options.tooltipView && (
              <>
                <span className={css.styleField}>
                  <span className={css.styleFieldLabel}>Tip height</span>
                  <span className={css.styleSegment} role="group" aria-label="Tooltip sub-chart height">
                    {TOOLTIP_HEIGHT_OPTIONS.map((item) => (
                      <button
                        key={item.value}
                        type="button"
                        aria-pressed={(options.tooltipView?.height ?? 120) === item.value}
                        onClick={() =>
                          onPatch({
                            tooltipView: { ...options.tooltipView!, height: item.value },
                          })
                        }
                      >
                        {item.label}
                      </button>
                    ))}
                  </span>
                </span>

                <span className={css.styleField}>
                  <span className={css.styleFieldLabel}>Tip side</span>
                  <span className={css.styleSegment} role="group" aria-label="Tooltip placement">
                    {TOOLTIP_PLACEMENT_OPTIONS.map((item) => (
                      <button
                        key={item.value}
                        type="button"
                        aria-pressed={(options.tooltipPlacement ?? "auto") === item.value}
                        onClick={() => onPatch({ tooltipPlacement: item.value as TooltipPlacementOption })}
                      >
                        {item.label}
                      </button>
                    ))}
                  </span>
                </span>
              </>
            )}
          </>
        )}

        {showThresholdScheme && (
          <span className={css.styleField}>
            <span className={css.styleFieldLabel}>Thresholds</span>
            <span className={css.schemeList} role="group" aria-label="Threshold color scheme">
              {THRESHOLD_COLOR_SCHEMES.map((scheme) => (
                <button
                  key={scheme.id}
                  type="button"
                  className={css.styleLookButton}
                  data-active={activeThresholdSchemeId === scheme.id ? "true" : undefined}
                  title={`Apply ${scheme.label} threshold colors`}
                  onClick={() =>
                    onPatch({
                      thresholds: buildThresholdsForScheme(widget, scheme),
                      ...(kind === "incident-calendar" ? { configPatch: { colorMode: "thresholds" } } : {}),
                    })
                  }
                >
                  <span className={css.paletteSwatches} aria-hidden="true">
                    <i style={{ background: scheme.ok }} />
                    <i style={{ background: scheme.warning }} />
                    <i style={{ background: scheme.critical }} />
                  </span>
                  {scheme.label}
                </button>
              ))}
            </span>
          </span>
        )}

        {summary.length > 0 && (
          <span className={css.styleSummary} title={summary.join(" · ")}>
            {summary.join(" · ")}
          </span>
        )}
      </div>
      {isTraces && traceIconsOpen && (
        <div className={css.traceIconsPanel} data-testid="trace-favicon-config-panel">
          <TraceIconConfigEditor
            compact
            mode={options.traceIconMode ?? "auto"}
            rules={options.traceIcons ?? []}
            faviconTemplate={options.traceFaviconTemplate}
            onChangeRules={(nextRules) => onPatch({ traceIcons: nextRules.length ? nextRules : null })}
            onChangeFaviconTemplate={(template) => onPatch({ traceFaviconTemplate: template ?? null })}
          />
        </div>
      )}
    </div>
  )
}

/** One line saying why a generated form has no text for an example. A Terraform block needs a layout of four whole numbers. */
function unavailableReason(form: SourceFormId, sources: ChartSourcesState, name: string): string {
  if (sources.status === "ready" && form === "terraform") return "Terraform is not available: the widget's layout is not four whole numbers, so it has no widget block."
  return `${name} is not available for this example.`
}

/** Crisp, language-distinct 13px vector marks for JSON, YAML, TypeScript, and Terraform. */
function SourceFormIcon({ form }: { form: SourceFormId }) {
  if (form === "json") {
    return (
      <span className={`${css.sourceFormIcon} ${css.sourceIconJson}`} data-source-icon="json" aria-hidden="true">
        <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
          <path d="M5.5 3C4.2 3 3.8 3.8 3.8 4.8v1.6c0 .8-.5 1.4-1.3 1.6.8.2 1.3.8 1.3 1.6v1.6c0 1 .4 1.8 1.7 1.8" />
          <path d="M10.5 3c1.3 0 1.7.8 1.7 1.8v1.6c0 .8.5 1.4 1.3 1.6-.8.2-1.3.8-1.3 1.6v1.6c0 1-.4 1.8-1.7 1.8" />
          <circle cx="8" cy="8" r="1" fill="currentColor" stroke="none" />
        </svg>
      </span>
    )
  }
  if (form === "yaml") {
    return (
      <span className={`${css.sourceFormIcon} ${css.sourceIconYaml}`} data-source-icon="yaml" aria-hidden="true">
        <svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round">
          <path d="M2.5 4h3.5M8.5 4h5" />
          <path d="M4.5 8h2.5M9.5 8h4" />
          <path d="M4.5 12h4M11 12h2.5" />
          <circle cx="7.2" cy="4" r="0.85" fill="currentColor" stroke="none" />
          <circle cx="8.2" cy="8" r="0.85" fill="currentColor" stroke="none" />
          <circle cx="9.7" cy="12" r="0.85" fill="currentColor" stroke="none" />
        </svg>
      </span>
    )
  }
  if (form === "typescript") {
    return (
      <span className={`${css.sourceFormIcon} ${css.sourceIconTs}`} data-source-icon="typescript" aria-hidden="true">
        <svg viewBox="0 0 16 16" width="13" height="13" fill="none">
          <rect x="1.5" y="1.5" width="13" height="13" rx="2.6" fill="currentColor" />
          <path d="M4.1 6.4h4.2M6.2 6.4v5.2" stroke="#fff" strokeWidth="1.45" strokeLinecap="round" />
          <path d="M12.2 7.2c-.3-.5-.9-.8-1.6-.8-.9 0-1.5.5-1.5 1.2 0 .7.5 1 1.4 1.2l.6.15c.7.15 1.1.5 1.1 1.15 0 .85-.7 1.45-1.7 1.45-.85 0-1.55-.35-1.85-.95" stroke="#fff" strokeWidth="1.35" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </span>
    )
  }
  return (
    <span className={`${css.sourceFormIcon} ${css.sourceIconTf}`} data-source-icon="terraform" aria-hidden="true">
      <svg viewBox="0 0 16 16" width="13" height="13" fill="currentColor">
        <polygon points="2.2,2 6,4.2 6,8.5 2.2,6.3" opacity="0.72" />
        <polygon points="6.6,4.6 10.4,6.8 10.4,11.1 6.6,8.9" />
        <polygon points="6.6,9.7 10.4,11.9 10.4,15 6.6,12.8" opacity="0.88" />
        <polygon points="11,6.8 14.4,4.8 14.4,9.1 11,11.1" opacity="0.78" />
      </svg>
    </span>
  )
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
            <SourceFormIcon form={item.id} />
            <span>{item.label}</span>
          </button>
        )
      })}
    </div>
  )
}

export default ChartBrowser
