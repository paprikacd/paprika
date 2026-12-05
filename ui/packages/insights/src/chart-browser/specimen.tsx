"use client"

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { AutoTileHeightProvider } from "../auto-tile-height"
import { DashboardCanvas } from "../canvas"
import { interpolateQuery, resolveDashboardVariables } from "../drilldown"
import { createQueryScheduler, createResolvedQueryFetcher } from "../query"
import type { RepositoryExample } from "../repository-examples"
import { SavedQueryLibraryProvider } from "../saved-query-context"
import { TraceFetcherProvider } from "../trace-waterfall"
import { resolveSavedQueryReference } from "../saved-queries"
import type { Dashboard, QueryRequest, Widget } from "../schema"
import type { RepositoryWorkspace } from "../shell/lazy-panels"
import { alignedDashboardEnd } from "../time-range"
import type { ChartSpecimen } from "./chart-types"

const NO_OP = () => {}
const keepPreview = (preview: ReactNode) => preview

export interface FoundSpecimen {
  readonly example: RepositoryExample
  readonly dashboard: Dashboard
  readonly widget: Widget
}

/** The example, dashboard and widget a specimen names, or undefined when the example library no longer has it. */
export function findSpecimen(examples: readonly RepositoryExample[], specimen: ChartSpecimen): FoundSpecimen | undefined {
  for (const example of examples) {
    const dashboard = example.sample.dashboards.find(item => item.id === specimen.dashboard)
    const widget = dashboard?.widgets.find(item => item.id === specimen.widget)
    if (dashboard && widget) return { example, dashboard, widget }
  }
  return undefined
}

/**
 * One widget of a sample dashboard, drawn by the dashboard canvas with the dashboard's own range, variables and saved
 * queries. It is read-only: no editing, drilldowns or selections. Its queries go to the sample data only.
 */
export function SpecimenTile({
  workspace,
  found,
  end,
  onIdealHeight,
}: {
  workspace: RepositoryWorkspace
  found: FoundSpecimen
  end: number
  onIdealHeight?: (heightPx: number) => void
}) {
  const { example, dashboard, widget } = found
  const queries = useMemo(() => example.sample.savedQueries ?? [], [example])
  const values = useMemo(() => resolveDashboardVariables(dashboard), [dashboard])
  const fetcher = useMemo(() => {
    const scheduler = createQueryScheduler((request: QueryRequest, signal: AbortSignal) => workspace.repositoryWorkspaceQuery(request, signal))
    return createResolvedQueryFetcher(scheduler, (request: QueryRequest) => {
      const { queryRef, ...resolved } = request
      if (queryRef) return { ...resolved, ...resolveSavedQueryReference(queryRef, queries, values, request.kind) }
      return { ...resolved, query: interpolateQuery(request.query, values) }
    })
  }, [workspace, queries, values])
  const fetchTrace = useMemo(
    () => (traceId: string, signal: AbortSignal) =>
      workspace.repositoryWorkspaceQuery(
        {
          providerId: widget.providerId || "sample-traces",
          kind: "traces",
          query: traceId,
          start: end - 3_600_000,
          end,
          step: 60,
        },
        signal,
      ),
    [workspace, widget.providerId, end],
  )
  const tile = useMemo(() => {
    let h = widget.layout.h
    if (widget.type === "traces" && widget.options?.traceView === "waterfall") {
      h = Math.max(h, 6)
    } else if (widget.type === "plugin" && widget.pluginId === "record-list") {
      h = Math.max(h, 6)
    }
    return {
      ...widget,
      layout: h !== widget.layout.h ? { ...widget.layout, h } : widget.layout,
      drilldowns: undefined,
      selectionBindings: undefined,
    }
  }, [widget])
  const board = useMemo<Dashboard>(() => ({ ...dashboard, widgets: [tile] }), [dashboard, tile])
  const reportHeight = useMemo(
    () => (onIdealHeight ? (_id: string, px: number) => onIdealHeight(px) : null),
    [onIdealHeight],
  )
  const canvas = (
    <DashboardCanvas
      dashboard={board}
      providers={workspace.repositoryWorkspaceProviders}
      fetcher={fetcher}
      end={alignedDashboardEnd(dashboard, end)}
      editing={false}
      onSelect={NO_OP}
      onLayout={NO_OP}
      variables={values}
      focus={{ widget: tile, render: keepPreview }}
    />
  )
  return (
    <SavedQueryLibraryProvider queries={queries} variables={dashboard.variables ?? []} values={values}>
      <TraceFetcherProvider fetchTrace={fetchTrace}>
        {reportHeight ? (
          <AutoTileHeightProvider onReport={reportHeight}>{canvas}</AutoTileHeightProvider>
        ) : (
          canvas
        )}
      </TraceFetcherProvider>
    </SavedQueryLibraryProvider>
  )
}

/** Mounts its children when the placeholder comes near the viewport, and keeps them mounted after that. */
export function MountWhenNear({ children, className, style }: { children: ReactNode; className?: string; style?: React.CSSProperties }) {
  const holder = useRef<HTMLDivElement>(null)
  // Without an observer (an old browser or a test), draw at once.
  const [near, setNear] = useState(() => typeof IntersectionObserver === "undefined")
  useEffect(() => {
    if (near || !holder.current) return
    const observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) setNear(true)
    }, { rootMargin: "400px 0px" })
    observer.observe(holder.current)
    return () => observer.disconnect()
  }, [near])
  return <div ref={holder} className={className} style={style}>{near ? children : null}</div>
}
