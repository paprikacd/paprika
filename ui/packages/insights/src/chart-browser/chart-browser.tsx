"use client"

import { useEffect, useMemo, useRef, useState } from "react"
import { GammaSelect } from "../gamma/select"
import gammaTheme from "../gamma/gamma-theme.module.css"
import styles from "../insights.module.css"
import { InsightsThemeToggle, useInsightsTheme } from "../insights-theme"
import { PageHead } from "../page/page"
import { hostLinksNavigate, useHostBridge } from "../platform/host-bridge"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import { useWidgetDefinitions } from "../widget-registry"
import { ChartGuide } from "./chart-guide"
import { ChartPage } from "./chart-page"
import { useChartSources } from "./chart-sources"
import type { ChartType } from "./chart-type"
import { CHART_GROUPS, CHART_TYPE_NOTES } from "./chart-types"
import { FamilyLine } from "./family-line"
import { ChartOverview } from "./overview"
import { PageLink } from "./page-link"
import { RouteLink, useChartRouter } from "./route"
import { GENERATED_FORMS, type SourceFormId } from "./widget-source"
import css from "./chart-browser.module.css"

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
 * Every chart type the widget library offers. It opens on all of them, grouped by the question they answer; each has a
 * page of its own (`&chart=<id>`), and one more page says how charts are drawn (`&guide=1`). Everything is drawn from
 * the example dashboards' sample data. It opens in place of the workspace, so it loads none of a workspace's
 * dashboards or providers.
 */
export function ChartBrowser({ dashboardsHref, exampleHref, loadWorkspace = loadRepositoryWorkspace }: ChartBrowserProps) {
  const { resolvedTheme } = useInsightsTheme()
  const definitions = useWidgetDefinitions()
  const router = useChartRouter()
  const { route, memory, open } = router
  // Embedded with no onNavigate there is nowhere to go back to, so there is no back link.
  const bridge = useHostBridge()
  const canLeave = hostLinksNavigate(bridge)
  const [workspace, setWorkspace] = useState<RepositoryWorkspace>()
  const [failed, setFailed] = useState(false)
  // The source form is one choice for the whole browser: it holds as the visitor moves between examples and chart types.
  const [sourceForm, setSourceForm] = useState<SourceFormId>("json")
  // The TypeScript programs load the first time they are chosen, and stay loaded.
  const sources = useChartSources(GENERATED_FORMS.includes(sourceForm))
  // One end for every preview, so the charts of one visit agree on what "now" is.
  const [end] = useState(() => Math.floor(Date.now() / 1000))

  // In the order of the line: by family, then as the widget library lists them.
  const types = useMemo<ChartType[]>(() => {
    const order = CHART_GROUPS.map(item => item.id as string)
    return definitions.flatMap(definition => {
      const note = CHART_TYPE_NOTES[definition.id]
      return note ? [{ definition, note }] : []
    }).sort((a, b) => order.indexOf(a.note.group) - order.indexOf(b.note.group))
  }, [definitions])
  // An address with a chart type that is gone shows them all.
  const selected = route.guide ? undefined : types.find(type => type.definition.id === route.chart)
  const family = selected && CHART_GROUPS.find(item => item.id === selected.note.group)
  const needsWorkspace = route.guide || selected !== undefined

  useEffect(() => {
    if (!needsWorkspace) return
    let current = true
    loadWorkspace().then(loaded => { if (current) setWorkspace(loaded) }, () => { if (current) setFailed(true) })
    return () => { current = false }
  }, [loadWorkspace, needsWorkspace])

  useEffect(() => {
    // An embedded browser leaves the host page's title alone.
    if (memory) return
    document.title = route.guide ? "How charts are drawn · Chart types" : selected ? `${selected.definition.label} · Chart types` : "Chart types"
  }, [selected, route.guide, memory])

  // Another page of the browser starts at its top, with its name focused. Moving between the stops of one line stays where it is.
  const heading = useRef<HTMLHeadingElement>(null)
  const place = route.guide ? "guide" : family?.id ?? "all"
  const shown = useRef(place)
  useEffect(() => {
    if (shown.current === place) return
    shown.current = place
    heading.current?.focus({ preventScroll: true })
    heading.current?.scrollIntoView?.({ block: "nearest" })
  }, [place])

  const actions = <>
    {canLeave && <PageLink className={css.quiet} href={dashboardsHref}>Dashboards</PageLink>}
    {place !== "all" && <RouteLink router={router} to={{}} className={css.quiet}>All chart types</RouteLink>}
    {!route.guide && <RouteLink router={router} to={{ guide: true }} className={css.quiet}>How charts are drawn</RouteLink>}
    {selected && (
      <GammaSelect aria-label="Another chart" value={selected.definition.id} onValueChange={chart => open({ chart })} searchable
        options={types.map(({ definition, note }) => ({ value: definition.id, label: definition.label, description: CHART_GROUPS.find(item => item.id === note.group)?.label }))} />
    )}
    {/* Not shown in the console: the bar above the page switches there. */}
    <InsightsThemeToggle />
  </>
  const titleProps = { ref: heading, tabIndex: -1 }

  return (
    <div className={`${styles.root} ${gammaTheme.scope} ${css.page}`} data-insights-theme={resolvedTheme} data-chart-browser="" data-embedded={memory || undefined} data-standalone={(!memory && !bridge.hostMenu) || undefined}>
      {route.guide ? (
        <PageHead title="How charts are drawn" titleProps={titleProps} say="Every part has one job and one rule. Press a part to read its rule." actions={actions} />
      ) : selected && family ? (
        <PageHead title={family.label} titleProps={titleProps} line={false} actions={actions}
          say={<><b className={css.name}>{selected.definition.label}.</b> {sentence(selected.definition.description)}</>} />
      ) : (
        <PageHead title="Chart types" titleProps={titleProps} line={false} actions={actions}
          say={`${types.length} ways to show a signal. Start from what you want to know.`} />
      )}
      {selected && <FamilyLine types={types.filter(type => type.note.group === selected.note.group)} selected={selected.definition.id} onChoose={chart => open({ chart })} />}
      {needsWorkspace && failed ? (
        <p role="alert" className={css.notice}>The example library could not be loaded. Reload the page to try again.</p>
      ) : route.guide ? (
        <ChartGuide types={types} workspace={workspace} end={end} router={router} />
      ) : selected ? (
        <ChartPage key={selected.definition.id} type={selected} workspace={workspace} end={end} exampleHref={exampleHref}
          sourceForm={sourceForm} onSourceForm={setSourceForm} sources={sources} />
      ) : (
        <ChartOverview types={types} router={router} />
      )}
    </div>
  )
}

/** The registry's descriptions have no full stop; here one follows a name that has one. */
const sentence = (text: string) => /[.?]$/.test(text) ? text : `${text}.`

export default ChartBrowser
