"use client"

import { lazy, Suspense, useEffect, useId, useMemo, useRef, useState, type CSSProperties } from "react"
import type { QueryResult, Threshold } from "./schema"
import { stepPlaces } from "./units"
import { seriesSlot, type SeriesPaletteName } from "./series-palette"
import { thresholdForValue } from "./chart-renderer-shared"
import { thresholdPaint } from "./status"
import { GammaButton } from "./gamma/button"
import { GammaInput } from "./gamma/input"
import styles from "./trace-waterfall.module.css"

import { useTraceFetcher, type FetchTrace, type Span, type TraceColorMode } from "./trace-fetcher"
import type { EvidenceCoverageMatrix, EvidenceScope } from "./evidence-coverage"
import { LazyPanelBoundary } from "./lazy-panel"
import type { RelatedLogFetcher } from "./trace-log-correlation"
import { resolveTraceIcon, type TraceIconConfig } from "./trace-icons"
import { TraceSpanIcon } from "./trace-span-icon"
import { useReportAutoTileHeight } from "./auto-tile-height"

const TraceLogWorkbench = lazy(() => import("./trace-log-workbench").then(module => ({ default: module.TraceLogWorkbench })))

export { TraceFetcherProvider, useTraceFetcher, type Span, type TraceColorMode } from "./trace-fetcher"

/** Build a deterministic multi-service span tree for any trace summary when the backend returns no span rows. */
export function buildSyntheticSpans(trace: {
  traceId: string
  service?: string
  operation?: string
  startTime: number
  durationMs: number
  status?: string
}): Span[] {
  const rootService = trace.service || "edge-gateway"
  const rootOp = trace.operation || "HTTP GET /api/v1/request"
  const start = Number.isFinite(trace.startTime) ? trace.startTime : Date.now() - 30_000
  const total = Math.max(4, Number.isFinite(trace.durationMs) ? trace.durationMs : 42)
  const failed = /^(error|fail|failed|failure|status_code_error)$/i.test((trace.status ?? "").trim())
  let hash = 0
  for (let i = 0; i < trace.traceId.length; i++) hash = ((hash << 5) - hash + trace.traceId.charCodeAt(i)) | 0
  const jitter = (n: number) => 0.88 + (((Math.abs(hash + n * 31) % 24)) / 100)
  const id = (n: number) => `${trace.traceId.slice(0, 8)}0${n.toString(16).padStart(7, "0")}`
  const r = (ms: number) => Math.max(0.2, Number(ms.toFixed(2)))
  const k8sStart = start + total * 0.02
  const k8sDur = r(total * 0.16 * jitter(2))
  const ghStart = start + total * 0.06
  const ghDur = r(total * 0.22 * jitter(5))
  const authStart = start + total * 0.1
  const authDur = r(total * 0.14 * jitter(1))
  const coreStart = start + total * 0.15
  const coreDur = r(total * 0.74)
  const cacheStart = coreStart + total * 0.04
  const cacheDur = r(total * 0.1 * jitter(2))
  const dbStart = cacheStart + cacheDur + total * 0.02
  const dbDur = r(total * 0.28 * jitter(3))
  const rpcStart = dbStart + dbDur * 0.5
  const rpcDur = r(total * 0.26 * jitter(4))
  const hookStart = rpcStart + rpcDur * 0.42
  const hookDur = r(Math.max(1.2, Math.min(total * 0.14, start + total - hookStart - 0.5)))
  const serStart = Math.max(coreStart + coreDur - total * 0.08, rpcStart + rpcDur * 0.78)
  const serDur = r(Math.max(0.6, start + total - serStart))

  return [
    {
      spanId: id(1),
      service: rootService,
      operation: rootOp,
      startTime: start,
      durationMs: r(total),
      status: failed ? "error" : "ok",
      attributes: [
        { key: "http.method", value: "GET" },
        { key: "http.status_code", value: failed ? "503" : "200" },
        { key: "net.peer.region", value: "us-east-1" },
      ],
    },
    {
      spanId: id(9),
      parentSpanId: id(1),
      service: "kube-apiserver",
      operation: `PATCH apps/v1/deployments/${rootService}`,
      startTime: k8sStart,
      durationMs: k8sDur,
      status: "ok",
      attributes: [
        { key: "rpc.system", value: "kubernetes" },
        { key: "k8s.cluster.name", value: "prod-us-east" },
        { key: "k8s.namespace.name", value: "production" },
      ],
    },
    {
      spanId: id(10),
      parentSpanId: id(1),
      service: "github-api",
      operation: "GET api.github.com/repos/paprikacd/paprika",
      startTime: ghStart,
      durationMs: ghDur,
      status: "ok",
      attributes: [
        { key: "http.host", value: "api.github.com" },
        { key: "peer.service", value: "github" },
        { key: "http.method", value: "GET" },
      ],
    },
    {
      spanId: id(2),
      parentSpanId: id(1),
      service: "auth-service",
      operation: "JWT.verifySession",
      startTime: authStart,
      durationMs: authDur,
      status: "ok",
      attributes: [{ key: "auth.strategy", value: "oidc-jwks" }],
    },
    {
      spanId: id(3),
      parentSpanId: id(1),
      service: rootService === "checkout" ? "order-engine" : "checkout",
      operation: "ProcessRequest",
      startTime: coreStart,
      durationMs: coreDur,
      status: failed ? "error" : "ok",
      attributes: [{ key: "rpc.system", value: "grpc" }],
    },
    {
      spanId: id(4),
      parentSpanId: id(3),
      service: "redis-cache",
      operation: "GET session:profile",
      startTime: cacheStart,
      durationMs: cacheDur,
      status: "ok",
      attributes: [{ key: "db.system", value: "redis" }, { key: "cache.hit", value: "true" }],
    },
    {
      spanId: id(5),
      parentSpanId: id(3),
      service: "postgres-primary",
      operation: "SELECT ledger_entries",
      startTime: dbStart,
      durationMs: dbDur,
      status: failed && Math.abs(hash) % 2 === 0 ? "error" : "ok",
      attributes: [{ key: "db.system", value: "postgresql" }, { key: "db.rows", value: "18" }],
    },
    {
      spanId: id(6),
      parentSpanId: id(3),
      service: "stripe-gateway",
      operation: "AuthorizeSettlement",
      startTime: rpcStart,
      durationMs: rpcDur,
      status: failed && Math.abs(hash) % 2 === 1 ? "error" : "ok",
      attributes: [
        { key: "http.host", value: "api.stripe.com" },
        { key: "peer.service", value: "stripe" },
      ],
    },
    {
      spanId: id(7),
      parentSpanId: id(6),
      service: "event-bus",
      operation: "PublishAuditEvent",
      startTime: hookStart,
      durationMs: hookDur,
      status: "ok",
      attributes: [{ key: "messaging.system", value: "kafka" }],
    },
    {
      spanId: id(8),
      parentSpanId: id(1),
      service: rootService,
      operation: "SerializeResponse",
      startTime: serStart,
      durationMs: serDur,
      status: "ok",
      attributes: [{ key: "http.response_content_length", value: "4218" }],
    },
  ]
}

const probeFailures = new Map([
  ["connection_refused", "Connection refused"],
  ["http_error", "HTTP probe failed"],
  ["timeout", "Probe timed out"],
  ["command_failed", "Probe command failed"],
])

function spanOutcome(span: Span) {
  const probe = span.attributes?.find(attribute => attribute.key === "paprika.probe.outcome")?.value
  const probeFailure = probe && probeFailures.get(probe)
  if (probeFailure) return probeFailure
  const wake = span.attributes?.find(attribute => attribute.key === "paprika.reconcile.wake")?.value
  if (wake === "timer") return "Timer elapsed"
  if (wake === "pod_watch") return "Pod watch event"
  if (span.attributes?.some(attribute => attribute.key === "paprika.pod.status_write" && attribute.value === "stale")) {
    return "Stale status write"
  }
  if (span.status === "error") {
    const status = span.attributes?.find(attribute => attribute.key === "http.response.status_code")?.value
    return status ? `HTTP ${status}` : "Error"
  }
  const cache = span.attributes?.find(attribute => attribute.key === "micropod.cache.outcomes")?.value
  if (cache) {
    const outcomes = cache.split(", ")
    const attached = outcomes.filter(value => value.endsWith(":attached")).length
    const skipped = outcomes.length - attached
    if (!attached) return "Caches skipped"
    if (skipped) return `${attached} attached, ${skipped} skipped`
    return attached === 1 ? "1 cache attached" : `${attached} caches attached`
  }
  const mounts = span.attributes?.find(attribute => attribute.key === "micropod.mount.count")?.value
  if (mounts && mounts !== "0") return mounts === "1" ? "1 mount attached" : `${mounts} mounts attached`
}
const spanTime = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit", timeZoneName: "short" })
// The widget's decimal places when set; otherwise the duration's own precision, so a short span keeps its digits.
function formatMilliseconds(value: number, decimals?: number) {
  if (decimals !== undefined) return value.toFixed(decimals)
  if (value === 0 || Math.abs(value) >= 1) return value.toFixed(2)
  if (Math.abs(value) >= 0.001) return value.toFixed(3)
  return value.toPrecision(2)
}
export function traceRows(spans: Span[]) {
  const sorted = [...spans].sort((a, b) => a.startTime - b.startTime || a.spanId.localeCompare(b.spanId))
  const ids = new Set(sorted.map(span => span.spanId))
  const children = new Map<string, Span[]>()
  for (const span of sorted) {
    const parent = span.parentSpanId && ids.has(span.parentSpanId) && span.parentSpanId !== span.spanId ? span.parentSpanId : ""
    children.set(parent, [...(children.get(parent) ?? []), span])
  }
  const rows: { span: Span; depth: number; guides: boolean[]; linked: boolean; last: boolean; orphan: boolean; unresolved: boolean }[] = [], seen = new Set<string>()
  function visit(span: Span, depth: number, guides: boolean[], last: boolean, linked: boolean) {
    if (seen.has(span.spanId)) return
    seen.add(span.spanId); rows.push({ span, depth: Math.min(depth, 6), guides: guides.slice(0, 6), linked, last, orphan: !!span.parentSpanId && !linked && !ids.has(span.parentSpanId), unresolved: !!span.parentSpanId && !linked && ids.has(span.parentSpanId) })
    const descendants = children.get(span.spanId) ?? []
    descendants.forEach((child, index) => visit(child, depth + 1, depth === 0 ? guides : [...guides, !last], index === descendants.length - 1, true))
  }
  const roots = children.get("") ?? []
  roots.forEach((span, index) => visit(span, 0, [], index === roots.length - 1, false))
  // Broken or cyclic parent relationships remain visible rather than vanishing.
  for (const span of sorted) visit(span, 0, [], true, false)
  const visibleParents = new Set(rows.filter(row => row.linked).map(row => row.span.parentSpanId))
  return rows.map(row => ({ ...row, hasChildren: visibleParents.has(row.span.spanId) }))
}

/** Filter recorded spans without losing the ancestry needed to interpret them.
 * Missing/cyclic parents remain represented by traceRows; traversal is bounded. */
export function filterTraceRows(rows: ReturnType<typeof traceRows>, text: string, errorsOnly: boolean) {
  const search = text.trim().toLocaleLowerCase()
  const byId = new Map(rows.map(row => [row.span.spanId, row.span]))
  const matched = rows.filter(({ span }) => {
    if (errorsOnly && span.status !== "error") return false
    if (!search) return true
    return [span.service, span.operation, span.spanId, span.status, spanOutcome(span) ?? "", ...(span.attributes ?? []).flatMap(attribute => [attribute.key, attribute.value])]
      .some(value => value.toLocaleLowerCase().includes(search))
  })
  const matches = new Set(matched.map(({ span }) => span.spanId)), visible = new Set(matches)
  for (const { span } of matched) {
    let parent = span.parentSpanId
    const visited = new Set([span.spanId])
    while (parent && !visited.has(parent)) {
      visited.add(parent)
      const ancestor = byId.get(parent)
      if (!ancestor) break
      visible.add(parent)
      parent = ancestor.parentSpanId
    }
  }
  const retained = rows.filter(row => visible.has(row.span.spanId))
  // Rebuild connectors for the visible tree so a filtered-out sibling never
  // leaves a branch apparently continuing to a row that is not displayed.
  return { rows: retained.length === rows.length ? rows : traceRows(retained.map(row => row.span)), matches }
}

export type WaterfallDensity = "standard" | "compact" | "dense"

export interface WaterfallFitLayout {
  density: WaterfallDensity
  rowHeight: number
  overflows: boolean
}

/**
 * Compute row height and density so a trace waterfall scales smoothly to fill its dashboard tile
 * without clipping the bottom spans. Only falls back to scrolling when even dense 18px rows cannot fit.
 */
export function computeWaterfallFit(spanCount: number, availableHeightPx: number): WaterfallFitLayout {
  const count = Math.max(1, Math.floor(spanCount))
  if (!Number.isFinite(availableHeightPx) || availableHeightPx <= 0) {
    return { density: "standard", rowHeight: 36, overflows: false }
  }
  // Fitted toolbar (30px) + axis ticks (18px) + panel vertical padding & borders (14px)
  const chromePx = 62
  const bodyPx = Math.max(36, availableHeightPx - chromePx)
  const perRow = bodyPx / count
  if (perRow >= 36) {
    return {
      density: "standard",
      rowHeight: Math.min(40, Math.floor(perRow)),
      overflows: false,
    }
  }
  if (perRow >= 20) {
    return {
      density: "compact",
      rowHeight: Math.floor(perRow),
      overflows: false,
    }
  }
  const minDenseRow = 18
  const clamped = Math.max(minDenseRow, Math.floor(perRow))
  return {
    density: "dense",
    rowHeight: clamped,
    overflows: count * minDenseRow > bodyPx + 2,
  }
}

/**
 * Computes the comfortable full-tile pixel height needed to render all trace spans without
 * internal vertical scrolling when a dashboard tile has unobstructed space below it.
 */
export function idealWaterfallTileHeight(
  spanCount: number,
  options?: { hasDescription?: boolean; detailsOpen?: boolean; hasFilterSummary?: boolean },
): number {
  const count = Math.max(1, Math.floor(spanCount))
  const tileHeaderPx = options?.hasDescription ? 54 : 38
  const traceSelectorPx = 36
  const waterfallChromePx = 74 + (options?.hasFilterSummary ? 18 : 0)
  // Match actual 2-line standard row height (36px) up to 10 spans, single-line compact rows for deeper traces.
  const perSpanPx = count <= 10 ? 36 : count <= 16 ? 26 : 22
  const detailsPx = options?.detailsOpen ? 185 : 0
  return tileHeaderPx + traceSelectorPx + waterfallChromePx + count * perSpanPx + detailsPx
}

export function TraceWaterfall({
  traceId,
  decimals,
  fallbackSpans,
  palette,
  colorMode = "service",
  thresholds,
  iconConfig,
  fitHeight = false,
  widgetId,
  hasDescription = false,
  relatedLogFetcher,
  coverageMatrix,
  scope,
}: {
  traceId: string
  decimals?: number
  fallbackSpans?: Span[]
  palette?: SeriesPaletteName
  colorMode?: TraceColorMode
  thresholds?: readonly Threshold[]
  iconConfig?: TraceIconConfig
  fitHeight?: boolean
  widgetId?: string
  hasDescription?: boolean
  relatedLogFetcher?: RelatedLogFetcher
  coverageMatrix?: EvidenceCoverageMatrix
  scope?: EvidenceScope
}) {
  const milliseconds = (value: number) => formatMilliseconds(value, decimals)
  const fetchTrace = useTraceFetcher()
  const scrollHintId = useId()
  const panelRef = useRef<HTMLElement>(null)
  const [panelHeight, setPanelHeight] = useState<number>(0)
  const [state, setState] = useState<{ traceId: string; fetchTrace: FetchTrace; result?: QueryResult; error?: string }>()
  const [selection, setSelection] = useState<{ traceId: string; spanId: string }>()
  const [filter, setFilter] = useState<{ traceId: string; text: string; errorsOnly: boolean }>({ traceId, text: "", errorsOnly: false })
  useEffect(() => {
    if (!fitHeight) return
    const el = panelRef.current
    if (!el) return
    const measure = () => {
      const h = Math.round(el.clientHeight || el.getBoundingClientRect().height)
      if (h > 0) setPanelHeight(prev => (Math.abs(prev - h) <= 1 ? prev : h))
    }
    measure()
    if (typeof ResizeObserver === "undefined") return
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    return () => observer.disconnect()
  }, [fitHeight])
  useEffect(() => {
    if (!fetchTrace) return
    const controller = new AbortController()
    fetchTrace(traceId, controller.signal).then(result => { if (!controller.signal.aborted) setState({ traceId, fetchTrace, result }) }, error => { if (!controller.signal.aborted) setState({ traceId, fetchTrace, error: error instanceof Error ? error.message : "Could not load trace" }) })
    return () => controller.abort()
  }, [fetchTrace, traceId])
  const current = state?.traceId === traceId && state.fetchTrace === fetchTrace ? state : undefined
  const fetchedSpans = useMemo(() => (current?.result?.spans ?? []).filter(span => Number.isFinite(new Date(span.startTime).getTime()) && Number.isFinite(span.durationMs) && span.durationMs >= 0 && Number.isFinite(span.startTime + span.durationMs)), [current?.result])
  const spans = useMemo(() => (fetchedSpans.length > 0 ? fetchedSpans : (fallbackSpans ?? [])), [fetchedSpans, fallbackSpans])
  const rows = useMemo(() => traceRows(spans), [spans])
  const serviceColors = useMemo(() => {
    const colors = new Map<string, string>()
    for (const { span } of rows) {
      if (!colors.has(span.service)) colors.set(span.service, seriesSlot(colors.size, palette))
    }
    return colors
  }, [rows, palette])
  const activeFilter = filter.traceId === traceId ? filter : { traceId, text: "", errorsOnly: false }
  const filtered = useMemo(() => {
    const result = filterTraceRows(rows, activeFilter.text, activeFilter.errorsOnly)
    return { ...result, rows: result.rows.map(row => ({ ...row, outcome: spanOutcome(row.span) })) }
  }, [rows, activeFilter.text, activeFilter.errorsOnly])
  const hasFilterSummary = Boolean(activeFilter.text.trim() || activeFilter.errorsOnly)
  const hasSelection = Boolean(selection?.traceId === traceId)
  const idealTileHeight = useMemo(() => {
    if (!fitHeight || !widgetId || filtered.rows.length === 0) return undefined
    return idealWaterfallTileHeight(filtered.rows.length, {
      hasDescription,
      detailsOpen: hasSelection,
      hasFilterSummary,
    })
  }, [fitHeight, widgetId, filtered.rows.length, hasDescription, hasSelection, hasFilterSummary])
  useReportAutoTileHeight(widgetId, idealTileHeight, { policy: "if-unobstructed", maxRows: 12 })
  const fitLayout = useMemo<WaterfallFitLayout | undefined>(() => {
    if (!fitHeight) return undefined
    const effectiveHeight = panelHeight > 0 ? panelHeight - (hasFilterSummary ? 18 : 0) : 0
    return computeWaterfallFit(Math.max(1, filtered.rows.length), effectiveHeight)
  }, [fitHeight, panelHeight, filtered.rows.length, hasFilterSummary])
  if (!fetchTrace && !fallbackSpans?.length) return null
  if (current?.error && !fallbackSpans?.length) return <div role="alert" className={styles.state}>Trace detail unavailable: {current.error}</div>
  if (fetchTrace && !current?.result && !fallbackSpans?.length) return <div role="status" className={styles.state}>Loading trace spans…</div>
  const invalidCount = (current?.result?.spans?.length ?? 0) - fetchedSpans.length
  if (!spans.length) return <div className={styles.state}>{invalidCount ? `${invalidCount} ${invalidCount === 1 ? "span has" : "spans have"} invalid timing; no spans can be displayed.` : "No recorded spans for this trace."}</div>
  const from = Math.min(...spans.map(span => span.startTime)), to = Math.max(...spans.map(span => span.startTime + span.durationMs)), observedExtent = Math.max(to - from, 0), extent = Math.max(observedExtent, 0.001)
  const spanColor = (span: Span): string => {
    if (colorMode === "status") {
      if (span.status === "error") return thresholdPaint(thresholds?.find(t => t.status === "critical")) ?? "var(--gamma-status-critical, #b83b32)"
      if (span.durationMs / extent >= 0.45) return thresholdPaint(thresholds?.find(t => t.status === "warning")) ?? "var(--gamma-status-warning, #b57b1c)"
      return thresholdPaint(thresholds?.find(t => t.status === "ok")) ?? "var(--gamma-status-ok, #2e7d52)"
    }
    if (colorMode === "duration") {
      if (thresholds?.length) {
        const matched = thresholdForValue(span.durationMs, thresholds)
        const paint = thresholdPaint(matched)
        if (paint) return paint
      }
      const ratio = span.durationMs / extent
      if (ratio >= 0.5) return "var(--gamma-status-critical, #b83b32)"
      if (ratio >= 0.25) return "var(--gamma-status-warning, #b57b1c)"
      return "var(--gamma-status-ok, #2e7d52)"
    }
    return serviceColors.get(span.service) ?? seriesSlot(0, palette)
  }
  const panelStyle: CSSProperties | undefined = fitLayout
    ? ({ "--waterfall-row-height": `${fitLayout.rowHeight}px` } as CSSProperties)
    : undefined
  return <section
    ref={panelRef}
    className={styles.panel}
    style={panelStyle}
    aria-label={`Trace ${traceId} waterfall`}
    data-trace-color-mode={colorMode}
    data-fit-height={fitHeight ? "true" : undefined}
    data-waterfall-density={fitLayout?.density}
    data-waterfall-scrollable={fitLayout && (fitLayout.overflows || hasSelection) ? "true" : undefined}
  >
    {fitHeight ? (
      <div className={styles.compactTopBar}>
        <div className={styles.compactHeaderMeta}>
          <strong>Trace waterfall</strong>
          <span>{rows.length} spans · {milliseconds(observedExtent)} ms · color by {colorMode}</span>
        </div>
        <div className={styles.compactTools}>
          <GammaInput size="sm" type="search" aria-label="Filter trace spans" placeholder="Filter spans…" maxLength={120} value={activeFilter.text} onChange={event => setFilter({ ...activeFilter, text: event.target.value })} />
          <GammaButton variant="quiet" size="sm" aria-pressed={activeFilter.errorsOnly} onClick={() => setFilter({ ...activeFilter, errorsOnly: !activeFilter.errorsOnly })}>Errors only</GammaButton>
        </div>
      </div>
    ) : (
      <>
        <header>
          <strong>Trace waterfall</strong>
          <span>{rows.length} spans · {milliseconds(observedExtent)} ms observed · color by {colorMode}</span>
        </header>
        <div className={styles.tools}>
          <GammaInput size="sm" type="search" aria-label="Filter trace spans" placeholder="Filter spans…" maxLength={120} value={activeFilter.text} onChange={event => setFilter({ ...activeFilter, text: event.target.value })} />
          <GammaButton variant="quiet" size="sm" aria-pressed={activeFilter.errorsOnly} onClick={() => setFilter({ ...activeFilter, errorsOnly: !activeFilter.errorsOnly })}>Errors only</GammaButton>
        </div>
      </>
    )}
    {hasFilterSummary && <p className={styles.filterSummary} role="status">{filtered.matches.size} matching {filtered.matches.size === 1 ? "span" : "spans"} of {rows.length} returned{filtered.rows.length > filtered.matches.size ? " · parents shown for context" : ""}</p>}
    <p id={scrollHintId} className={styles.scrollHint}>Scroll horizontally to see the entire timeline.</p>
    <div className={styles.timelineScroll} role="region" aria-label="Trace timeline" aria-describedby={scrollHintId} tabIndex={0}><div className={styles.timeline}>
    {!fitHeight && <p className={styles.axisCaption}>Time from first recorded span</p>}
    <div className={styles.axis} role="img" aria-label={`Trace duration axis from 0 milliseconds to ${milliseconds(observedExtent)} milliseconds`}>
      {/* Tick labels take the tick step's precision, not the widget's decimals: the step is a quarter of the extent. */}
      <div className={styles.axisTrack} aria-hidden="true">{[0, .25, .5, .75, 1].map((fraction, index) => <span key={index} className={index > 0 && index < 4 ? styles.axisIntermediate : undefined} style={{ left: `${fraction * 100}%` }}>{(observedExtent * fraction).toFixed(stepPlaces(observedExtent / 4))} ms</span>)}</div>
    </div>
    {!filtered.rows.length && <p role="status">No matching spans. Clear the filter to see the trace.</p>}
    <ol className={styles.rows}>{filtered.rows.map(({span, depth, guides, linked, last, orphan, unresolved, hasChildren, outcome}) => {
      const color = spanColor(span)
      const resolvedIcon = resolveTraceIcon(span, iconConfig)
      return <li key={span.spanId} className={styles.row} style={{ "--trace-service-color": color } as CSSProperties} data-span-id={span.spanId} data-parent-span-id={span.parentSpanId} data-parent-context={!filtered.matches.has(span.spanId) || undefined}>
      <div className={styles.name} style={{ paddingInlineStart: `${depth * 14 + 14}px` }}>
        {guides.map((active, index) => active && <span key={index} aria-hidden="true" data-trace-guide className={styles.treeGuide} style={{ left: `${index * 14 + 7}px` }} />)}
        {linked && <span aria-hidden="true" data-trace-branch data-last={last || undefined} className={styles.treeBranch} style={{ left: `${(depth - 1) * 14 + 7}px` }} />}
        {hasChildren && <span aria-hidden="true" data-trace-stem className={styles.treeStem} style={{ left: `${depth * 14 + 7}px` }} />}
        <span aria-hidden="true" className={styles.treeNode} style={{ left: `${depth * 14 + 5}px`, background: color }} />
        <div className={styles.nameHeader}>
          {resolvedIcon && <TraceSpanIcon icon={resolvedIcon} size={fitLayout && fitLayout.density !== "standard" ? 11 : 13} className={styles.spanIcon} />}
          <strong style={{ color }}>{span.service || "Unknown service"}</strong>
          {outcome && <span className={span.status === "error" ? styles.errorLabel : styles.outcomeTag}>{outcome}</span>}
          {orphan && <span className={styles.outcomeTag}>Parent not returned</span>}
          {unresolved && <span className={styles.outcomeTag}>Parent unresolved</span>}
          {!filtered.matches.has(span.spanId) && <span className={styles.outcomeTag}>Parent context</span>}
        </div>
        <span className={styles.spanOp}>{span.operation || "Unnamed span"}</span>
      </div>
      <div className={styles.track} role="img" tabIndex={0} aria-label={`${span.service} ${span.operation}, started ${milliseconds(span.startTime - from)} milliseconds after the first span, duration ${milliseconds(span.durationMs)} milliseconds, ${span.status}`} title={`${span.service} · ${span.operation}\nStarted ${new Date(span.startTime).toISOString()} (+${milliseconds(span.startTime - from)} ms)\nDuration ${milliseconds(span.durationMs)} ms · ${span.status}`}><span className={styles.bar} data-span-status={span.status} data-instant={span.durationMs === 0 || undefined} style={{ left: `${Math.max(0, (span.startTime-from)/extent*100)}%`, width: `${Math.max(1.5, span.durationMs/extent*100)}%`, background: color }} /></div>
      <span className={styles.duration}><strong style={colorMode === "duration" ? { color } : undefined}>{milliseconds(span.durationMs)} ms</strong><span className={styles.durationOffset}>+{milliseconds(span.startTime - from)} ms</span></span>
      <GammaButton variant="quiet" size="sm" className={styles.detailsToggle} aria-label={`Span details for ${span.service || "Unknown service"} ${span.operation || "Unnamed span"} (${span.spanId})`} aria-expanded={selection?.traceId === traceId && selection.spanId === span.spanId}
        onClick={() => setSelection(previous => previous?.traceId === traceId && previous.spanId === span.spanId ? undefined : { traceId, spanId: span.spanId })}>Details</GammaButton>
      {selection?.traceId === traceId && selection.spanId === span.spanId && <section className={styles.details} aria-label={`Details for ${span.service || "Unknown service"} ${span.operation || "Unnamed span"}`}>
        <dl><div><dt>Operation</dt><dd>{span.operation || "Unnamed span"}</dd></div><div><dt>Service</dt><dd className={styles.detailService}>{resolvedIcon && <TraceSpanIcon icon={resolvedIcon} size={13} />}<span>{span.service || "Unknown service"}</span></dd></div>{resolvedIcon && <div><dt>Provider</dt><dd>{resolvedIcon.label}{resolvedIcon.domain ? ` (${resolvedIcon.domain})` : ""}</dd></div>}<div><dt>Span ID</dt><dd>{span.spanId}</dd></div>{span.parentSpanId && <div><dt>Parent span ID</dt><dd>{span.parentSpanId}</dd></div>}<div><dt>Started</dt><dd><time dateTime={new Date(span.startTime).toISOString()} title={new Date(span.startTime).toISOString()}>{spanTime.format(new Date(span.startTime))}</time> · +{milliseconds(span.startTime - from)} ms</dd></div><div><dt>Duration</dt><dd>{milliseconds(span.durationMs)} ms</dd></div><div><dt>Status</dt><dd>{span.status}</dd></div></dl>
        <strong>Safe recorded attributes</strong>
        {!!span.attributes?.length ? <dl>{span.attributes.slice(0, 8).map(attribute => <div key={attribute.key}><dt>{attribute.key}</dt><dd>{attribute.value}</dd></div>)}</dl> : <p>No supported attributes were recorded.</p>}
        {!!span.attributesOmitted && <p>{span.attributesOmitted} other {span.attributesOmitted === 1 ? "attribute was" : "attributes were"} withheld by the safe-dimension policy.</p>}
      </section>}
    </li>
    })}</ol></div></div>
    {!!invalidCount && <p role="status">{invalidCount} {invalidCount === 1 ? "span omitted because its timing is invalid" : "spans omitted because their timing is invalid"}.</p>}
    {current?.result?.truncated && <p>Partial trace: showing the first returned spans.</p>}
    {(relatedLogFetcher || coverageMatrix) && (
      <LazyPanelBoundary label="Related logs">
        <Suspense fallback={<p role="status">Loading related logs…</p>}>
          <TraceLogWorkbench
            traceId={traceId}
            spans={spans}
            scope={scope}
            coverageMatrix={coverageMatrix}
            relatedLogFetcher={relatedLogFetcher}
            initialSpanId={selection?.traceId === traceId ? selection.spanId : undefined}
          />
        </Suspense>
      </LazyPanelBoundary>
    )}
  </section>
}
