"use client"

import { useId, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type MouseEvent, type ReactNode } from "react"
import { ArrowUpRight, ChevronLeft, ChevronRight, Maximize2, Minimize2 } from "lucide-react"
import { GammaButton } from "../gamma/button"
import { GammaInput } from "../gamma/input"
import { EmptyState, formatMetric, thresholdForValue } from "../chart-renderers"
import { thresholdPaint } from "../status"
import { seriesSlot } from "../series-palette"
import type { WidgetRendererProps } from "../widget-registry"
import type { DrilldownContext } from "../drilldown"
import type { QueryResult } from "../schema"
import { truncationNote, type TruncationSource } from "../truncation"
import {
  buildConnectionMap, buildIncidentCalendar, buildPipelineTopology, computeTopologyFitScale,
  connectionMapConfig, incidentCalendarConfig, pipelineTopologyConfig, statusTone,
} from "./operational-records-data"
import { TopologyEdgeTooltip, TopologyNodeTooltip } from "./topology-tooltip-charts"
import "../lazy-style-boundary.css?operational-records"
import styles from "./operational-records.module.css"
import { ObservationDetails, type TooltipPlacementOptions } from "../observation-tooltip"
import { TooltipDetail, TooltipFact } from "../tooltip-content"
import { readTooltipPlacement } from "../tooltip-position"
import { TooltipSubWidget } from "../tooltip-widgets"
import { formatBounds } from "../units"
import { GeographicPlot } from "../geographic-plot"
import { MAP_REGIONS, projectToRegion } from "../map-regions"
import { densityRampGradient, sampleDensityHex } from "../density-palette"
import { readableTextColor } from "../appearance"
import { useInsightsTheme } from "../insights-theme"

const metric = (value: number | null, unit: string, decimals?: number) => value === null ? "No observed value" : formatMetric(value, unit === "percent" ? "%" : unit, false, decimals)
// Compact spoken labels avoid floating-point artifacts; the selected context
// continues to carry the original unrounded source coordinate.
const coordinate = (value: number) => String(Number(value.toFixed(4)))

function Inspect({label, context, details, children, className, props, selectOnFocus, avoidWidget, tabIndex, mark, observationKey, options}: {
  label: string; context: DrilldownContext; details: ReactNode; children: ReactNode; className?: string; props: WidgetRendererProps; selectOnFocus?: boolean; avoidWidget?: boolean; tabIndex?: number; mark?: boolean; observationKey?: string; options?: TooltipPlacementOptions
}) {
  const tooltipView = !props.embedded ? props.widget.options?.tooltipView : undefined
  const content = tooltipView ? (
    <>
      {details}
      <TooltipSubWidget
        view={tooltipView}
        series={{ name: context.series ?? label, labels: context.labels ?? {}, points: [] }}
        point={{ timestamp: context.timestamp ?? Number.NaN, value: context.value ?? null }}
        unit={props.widget.unit}
        color={props.widget.color}
      />
    </>
  ) : details
  return <ObservationDetails label={label} className={className} details={content} revision={props.result} observationKey={observationKey}
    selectOnFocus={selectOnFocus} avoidWidget={avoidWidget} tabIndex={tabIndex} mark={mark} options={options ?? readTooltipPlacement(props.widget.options)}
    enabled={!props.embedded && props.widget.options?.showTooltip !== false}
    onSelect={!props.embedded && props.onContextChange ? () => props.onContextChange!(context) : undefined}>{children}</ObservationDetails>
}

function Detail({title, children}: {title: string; children: ReactNode}) {
  return <TooltipDetail title={title}>{children}</TooltipDetail>
}
function Fact({label, children}: {label: string; children: ReactNode}) {
  return <TooltipFact label={label}>{children}</TooltipFact>
}
function Status({value}: {value: string}) {
  return value ? <span className={styles.status} data-tone={statusTone(value)}><i aria-hidden="true"/>{value}</span> : <span className={styles.muted}>Status not supplied</span>
}
function Notes({children, result, truncated}: {children: ReactNode; result: TruncationSource; truncated?: boolean}) {
  const note = truncated ? truncationNote(result) : undefined
  return <div className={styles.notes} role="status">{children}{note && <span>{note}</span>}</div>
}

function PipelineViewport({children, width, height, embedded, scaleMode, onFitScaleChange}: {
  children: ReactNode; width: number; height: number; embedded?: boolean; scaleMode: "fit" | "actual"; onFitScaleChange?: (fitScale: number) => void
}) {
  const id = useId()
  const [viewport, setViewport] = useState<HTMLDivElement | null>(null)
  const [viewportSize, setViewportSize] = useState({width: 0, height: 0})
  const [position, setPosition] = useState({left: 0, maximum: 0, verticalMaximum: 0})
  useLayoutEffect(() => {
    if (!viewport) return
    const measureScroll = () => {
      const left = viewport.scrollLeft, maximum = Math.max(0, viewport.scrollWidth - viewport.clientWidth)
      const verticalMaximum = Math.max(0, viewport.scrollHeight - viewport.clientHeight)
      setPosition(previous => previous.left === left && previous.maximum === maximum && previous.verticalMaximum === verticalMaximum ? previous : {left, maximum, verticalMaximum})
    }
    const measureSize = () => {
      const cw = viewport.clientWidth, ch = viewport.clientHeight
      setViewportSize(previous => previous.width === cw && previous.height === ch ? previous : {width: cw, height: ch})
      measureScroll()
    }
    measureSize()
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measureSize)
    observer?.observe(viewport)
    viewport.addEventListener("scroll", measureScroll, {passive: true})
    return () => { observer?.disconnect(); viewport.removeEventListener("scroll", measureScroll) }
  }, [viewport, width, height, scaleMode])
  const fitScale = useMemo(() => computeTopologyFitScale(width, height, viewportSize.width, viewportSize.height), [width, height, viewportSize.width, viewportSize.height])
  useLayoutEffect(() => { onFitScaleChange?.(fitScale) }, [fitScale, onFitScaleChange])
  const scale = scaleMode === "fit" ? fitScale : 1
  const scaledWidth = Math.ceil(width * scale)
  const scaledHeight = Math.ceil(height * scale)
  const move = (direction: number) => viewport?.scrollBy({left: direction * Math.max(120, viewport.clientWidth * .8)})
  return <>
    {(position.maximum > 1 || position.verticalMaximum > 1) && !embedded && <div className={styles.diagramNavigation}>
      <span id={`${id}-guidance`}>Scroll to explore all stages{position.verticalMaximum > 1 ? " vertically" : ""}</span>
      {position.maximum > 1 && <><GammaButton size="sm" iconOnly variant="quiet" aria-label="Previous pipeline stages" aria-controls={id} disabled={position.left <= 1} onClick={() => move(-1)}><ChevronLeft size={15}/></GammaButton>
      <GammaButton size="sm" iconOnly variant="quiet" aria-label="Next pipeline stages" aria-controls={id} disabled={position.left >= position.maximum - 1} onClick={() => move(1)}><ChevronRight size={15}/></GammaButton></>}
    </div>}
    <div ref={setViewport} id={id} className={styles.topologyScroll} data-topology-scale={scaleMode} style={{minHeight: `min(${scaledHeight + 14}px, 65%)`}} role="region" aria-label="Pipeline diagram" aria-describedby={!embedded && (position.maximum > 1 || position.verticalMaximum > 1) ? `${id}-guidance` : undefined} tabIndex={embedded ? undefined : 0}>
      <div className={styles.topologyStage} style={{width: scaledWidth, height: scaledHeight}}>
        <div className={styles.topologyPlane} style={{width, height, transform: scale < 0.999 ? `scale(${scale})` : undefined, transformOrigin: "top left"}}>
          {children}
        </div>
      </div>
    </div>
  </>
}

export function ConnectionMap(props: WidgetRendererProps) {
  const {widget, result} = props
  const config = useMemo(() => connectionMapConfig.parse(widget.config ?? {}), [widget.config])
  const data = useMemo(() => result.records ? buildConnectionMap(result.records, config) : undefined, [result.records, config])
  const [locationSearch, setLocationSearch] = useState("")
  const [locationPage, setLocationPage] = useState(0)
  const [overlap, setOverlap] = useState<{records: QueryResult["records"]; keys: string[]}>()
  const overlapPicker = useRef<HTMLElement>(null), overlapOpener = useRef<HTMLButtonElement | null>(null)
  useLayoutEffect(() => {
    const picker = overlapPicker.current
    if (!picker || !overlap || overlap.records !== result.records) return
    picker.scrollIntoView?.({block:"nearest"})
    picker.focus({preventScroll:true})
  }, [overlap, result.records])
  if (!data) return <EmptyState/>
  const unit = widget.unit || data.valueUnit, decimals = widget.options?.decimals
  const maximum = Math.max(1, ...data.locations.flatMap(location => location.value === null ? [] : [Math.abs(location.value)]))
  const density = config.display === "density", showGrid = config.showGrid ?? !density, showCoordinates = config.showCoordinates ?? !density
  const mapStyle = widget.options?.mapStyle ?? "editorial"
  const mapRegion = widget.options?.mapRegion ?? "global"
  const mapZoomEnabled = widget.options?.mapZoomEnabled !== false
  const mapMaxZoom = widget.options?.mapMaxZoom ?? 8
  const mapInitialZoom = widget.options?.mapInitialZoom ?? 1
  const mapShowCountryBorders = widget.options?.mapShowCountryBorders !== false
  const mapShowStateBorders = widget.options?.mapShowStateBorders
  const mapShowLabels = widget.options?.mapShowLabels === true
  const palette = widget.options?.palette
  const thresholds = widget.options?.thresholds ?? []
  const projectedLocations = data.locations.map(location => {
    const projected = projectToRegion(location.latitude, location.longitude, mapRegion)
    return { ...location, rx: projected.x, ry: projected.y, inside: projected.inside }
  })
  const visibleLocations = mapRegion === "global" ? projectedLocations : projectedLocations.filter(loc => loc.inside)
  const outsideRegion = projectedLocations.length - visibleLocations.length
  const largeMap = visibleLocations.length > 20
  const matchingLocations = visibleLocations.filter(location => `${location.label} ${location.status}`.toLocaleLowerCase().includes(locationSearch.trim().toLocaleLowerCase()))
  const pages = Math.max(1, Math.ceil(matchingLocations.length / 20)), currentPage = Math.min(locationPage, pages - 1)
  const displayedLocations = matchingLocations.slice(currentPage * 20, (currentPage + 1) * 20)
  const overlapKeys = new Set(overlap && overlap.records === result.records ? overlap.keys : [])
  const overlaps = visibleLocations.filter(location => overlapKeys.has(location.key))
  const chooseOverlaps = (event: MouseEvent<HTMLDivElement>) => {
    if (props.embedded || event.detail === 0 || !(event.target instanceof Element) || !event.target.closest("[data-map-location-key]") || typeof document.elementsFromPoint !== "function") return
    const plane = event.currentTarget
    const keys = [...new Set(document.elementsFromPoint(event.clientX, event.clientY).flatMap(element => {
      const marker = element.closest<HTMLElement>("[data-map-location-key]")
      return marker && plane.contains(marker) && marker.dataset.mapLocationKey !== undefined ? [marker.dataset.mapLocationKey] : []
    }))]
    if (keys.length < 2) return
    event.preventDefault(); event.stopPropagation()
    overlapOpener.current = event.target.closest<HTMLButtonElement>("button")
    setOverlap({records: result.records, keys})
  }
  const closeOverlaps = () => {
    setOverlap(undefined)
    if (overlapOpener.current?.isConnected) overlapOpener.current.focus({preventScroll:true})
  }
  const details = (location: typeof data.locations[number]) => <Detail title={location.label}>
    {config.value && <Fact label="Observed value">{metric(location.value, unit, decimals)}</Fact>}
    <Fact label="Latitude">{location.latitude.toFixed(4)}°</Fact><Fact label="Longitude">{location.longitude.toFixed(4)}°</Fact>
    {location.status && <Status value={location.status}/>}
    <dl className={styles.labels}>{Object.entries(location.context.labels ?? {}).filter(([key]) => ![config.latitude, config.longitude, config.label, config.value, config.status].includes(key)).map(([key, value]) => <div key={key}><dt>{key}</dt><dd>{value}</dd></div>)}</dl>
  </Detail>
  const defaultPointColor = palette ? seriesSlot(0, palette) : widget.color ?? "var(--gamma-chart-3)"
  return <div className={styles.wrapper} data-operational-chart="connection-map" data-map-style={mapStyle} data-map-region={mapRegion} data-choosing-locations={overlaps.length > 1 || undefined}>
    {data.locations.length ? <>
      <GeographicPlot
        showGrid={showGrid}
        showCoordinates={showCoordinates}
        density={density}
        mapStyle={mapStyle}
        mapRegion={mapRegion}
        mapZoomEnabled={mapZoomEnabled && !props.embedded}
        mapMaxZoom={mapMaxZoom}
        mapInitialZoom={mapInitialZoom}
        mapShowCountryBorders={mapShowCountryBorders}
        mapShowStateBorders={mapShowStateBorders}
        mapShowLabels={mapShowLabels}
        onClickCapture={chooseOverlaps}
      >
        {visibleLocations.map(location => {
          const thresholdColor = location.value === null ? undefined : thresholdPaint(thresholdForValue(location.value, thresholds))
          const pointColor = location.value === null ? undefined : thresholdColor ?? defaultPointColor
          const hasExplicitColor = Boolean(thresholdColor || palette)
          return <div key={location.key} data-map-location-key={location.key} className={styles.mapMarker} style={{left:`${location.rx*100}%`,top:`${location.ry*100}%`,"--point-size":`${location.value === null ? density ? 5 : 9 : density ? 4 + Math.sqrt(Math.abs(location.value)/maximum)*5 : 9 + Math.sqrt(Math.abs(location.value)/maximum)*13}px`,"--point-color":pointColor} as CSSProperties}>
            <Inspect mark props={props} selectOnFocus={false} avoidWidget tabIndex={largeMap && !props.embedded ? -1 : undefined} label={`${location.label} · ${coordinate(location.latitude)}°, ${coordinate(location.longitude)}°${config.value ? ` · ${metric(location.value, unit, decimals)}` : ""}`} context={location.context} className={styles.mapPoint} details={details(location)}>
              <span className={styles.dot} data-tone={hasExplicitColor ? undefined : statusTone(location.status)} data-custom-color={hasExplicitColor || undefined} data-missing={config.value && location.value===null || undefined}/>
            </Inspect>
          </div>
        })}
      </GeographicPlot>
      {overlaps.length > 1 && <section ref={overlapPicker} tabIndex={-1} className={styles.overlapPicker} role="region" aria-label="Locations under this point" onKeyDown={event => { if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); closeOverlaps() } }}>
        <header><strong>{overlaps.length} locations under this point</strong><GammaButton size="sm" variant="quiet" aria-label="Close location choices" onClick={closeOverlaps}>Close</GammaButton></header>
        <p>Choose a recorded location; coordinates are unchanged.</p>
        <div className={styles.overlapList} role="region" aria-label="Overlapping locations" tabIndex={0}>{overlaps.map(location => <Inspect key={location.key} props={props} selectOnFocus={false} label={`Inspect overlapping location ${location.label}`} context={location.context} details={details(location)} className={styles.locationRow}><span className={styles.name}>{location.label}<small>{coordinate(location.latitude)}°, {coordinate(location.longitude)}°</small></span>{config.value && <span className={styles.value}>{metric(location.value, unit, decimals)}</span>}{location.status && <Status value={location.status}/>}</Inspect>)}</div>
      </section>}
      {config.showLocations !== false && !largeMap && visibleLocations.length > 0 && <div className={styles.locationList} aria-label="Location observations">
        {visibleLocations.map(location => <Inspect key={location.key} props={props} selectOnFocus={false} label={`Inspect location ${location.label}`} context={location.context} details={details(location)} className={styles.locationRow}>
          <span className={styles.name}>{location.label}<small>{location.latitude.toFixed(2)}°, {location.longitude.toFixed(2)}°</small></span>
          {config.value && <span className={styles.value}>{metric(location.value, unit, decimals)}</span>}
          {location.status && <Status value={location.status}/>}
        </Inspect>)}
      </div>}
      {!props.embedded && (largeMap || density && config.showLocations === false) && <details className={styles.densityLocations} open={config.showLocations !== false ? true : undefined}><summary>Explore locations{largeMap ? ` · ${visibleLocations.length} displayed` : ""}</summary><div className={styles.locationExplorer}>
        {largeMap && <GammaInput size="sm" aria-label="Filter locations" placeholder="Filter locations…" value={locationSearch} onChange={event => { setLocationSearch(event.target.value); setLocationPage(0) }}/>}
        <div className={styles.densityLocationList} role="region" aria-label="Location observations">{displayedLocations.map(location => <Inspect key={location.key} props={props} selectOnFocus={false} label={`Inspect location ${location.label}`} context={location.context} details={details(location)} className={styles.locationRow}><span className={styles.name}>{location.label}<small>{location.latitude.toFixed(2)}°, {location.longitude.toFixed(2)}°</small></span>{config.value && <span className={styles.value}>{metric(location.value, unit, decimals)}</span>}{location.status && <Status value={location.status}/>}</Inspect>)}{matchingLocations.length === 0 && <p className={styles.emptyLocations}>No locations match this filter.</p>}</div>
        {largeMap && <div className={styles.locationPages}><GammaButton size="sm" variant="quiet" disabled={currentPage === 0} onClick={() => setLocationPage(currentPage - 1)}>Previous</GammaButton><span aria-live="polite">{matchingLocations.length ? `${currentPage * 20 + 1}–${Math.min((currentPage + 1) * 20, matchingLocations.length)} of ${matchingLocations.length}` : "0 locations"}</span><GammaButton size="sm" variant="quiet" disabled={currentPage + 1 >= pages} onClick={() => setLocationPage(currentPage + 1)}>Next</GammaButton></div>}
      </div></details>}
      {config.value && widget.options?.showLegend !== false && thresholds.length > 0 && <div className={styles.mapLegend} role="group" aria-label="Location value thresholds">{thresholds.map((threshold,index) => <span key={index}><i style={{background:thresholdPaint(threshold)}}/>{threshold.label || (index === 0 ? thresholds.length === 1 ? "All values" : `Below ${metric(thresholds[1].value,unit,decimals)}` : `≥ ${metric(threshold.value,unit,decimals)}`)}</span>)}</div>}
    </> : <EmptyState/>}
    <Notes result={result} truncated={data.frame.truncated}>
      {mapRegion !== "global" && <span>Region: {MAP_REGIONS[mapRegion]?.label ?? mapRegion} ({visibleLocations.length} of {data.locations.length} shown{outsideRegion > 0 ? `, ${outsideRegion} outside` : ""})</span>}
      {config.value && widget.options?.showLegend !== false && <span>Marker size: absolute observed value</span>}
      {data.invalid > 0 && <span>{data.invalid} records have missing or invalid coordinates</span>}
      {data.omitted > 0 && <span>{data.omitted} additional locations omitted by the point limit</span>}
    </Notes>
  </div>
}

export function PipelineTopology(props: WidgetRendererProps) {
  const {widget, result} = props
  const arrowId = useId()
  const [scaleMode, setScaleMode] = useState<"fit" | "actual">("fit")
  const [fitScale, setFitScale] = useState(1)
  const [hoveredNode, setHoveredNode] = useState<string | null>(null)
  const config = useMemo(() => pipelineTopologyConfig.parse(widget.config ?? {}), [widget.config])
  const data = useMemo(() => result.records ? buildPipelineTopology(result.records, config) : undefined, [result.records, config])
  const connectedNodes = useMemo(() => {
    if (!hoveredNode || !data) return null
    const set = new Set<string>([hoveredNode])
    for (const edge of data.edges) {
      if (edge.source === hoveredNode) set.add(edge.target)
      if (edge.target === hoveredNode) set.add(edge.source)
    }
    return set
  }, [hoveredNode, data])
  if (!data) return <EmptyState/>
  const unit = widget.unit || data.valueUnit, decimals = widget.options?.decimals
  const formatVal = (value: number | null) => metric(value, unit, decimals)
  const pipelineStyle = widget.options?.pipelineStyle ?? "editorial"
  const palette = widget.options?.palette
  const thresholds = widget.options?.thresholds ?? []
  const nodeById = new Map(data.nodes.map(node => [node.id, node]))
  const maxEdgeVal = Math.max(1, ...data.edges.map(edge => Math.abs(edge.value ?? edge.observations)))
  const toneColor = (tone: ReturnType<typeof statusTone>) => {
    if (tone === "critical") return "var(--gamma-status-critical, var(--gamma-danger, #c43d2d))"
    if (tone === "warning") return "var(--gamma-status-warning, var(--gamma-warning, #c27c1c))"
    if (tone === "positive") return "var(--gamma-status-ok, var(--gamma-success, #238651))"
    return undefined
  }
  const edgeColorFor = (edge: typeof data.edges[number], idx: number) => {
    if (thresholds.length > 0 && edge.value !== null) {
      const tColor = thresholdPaint(thresholdForValue(edge.value, thresholds))
      if (tColor) return tColor
    }
    const statusCol = toneColor(statusTone(edge.status))
    if (statusCol && !palette) return statusCol
    return palette ? seriesSlot(idx % 6, palette) : statusCol ?? "var(--gamma-chart-3)"
  }
  const edgeColors = data.edges.map((edge, idx) => edgeColorFor(edge, idx))
  const uniqueColors = [...new Set(edgeColors)]
  const markerIdFor = (color: string) => `${arrowId}-${uniqueColors.indexOf(color)}`
  const hasDrilldowns = Boolean(widget.drilldowns?.length && !props.embedded)
  const tooltipOpts: TooltipPlacementOptions = { maxWidth: 348, maxHeight: 520 }
  return <div className={styles.wrapper} data-operational-chart="pipeline-topology" data-pipeline-style={pipelineStyle}>
    <div className={styles.caption}>
      <span>
        {data.nodes.length} stages · {data.edges.length} connections
        {hasDrilldowns && <span className={styles.captionHint}> · Click any stage to inspect &amp; drill down</span>}
      </span>
      <span className={styles.captionRight}>
        {data.cycles>0 && <span>{data.cycles} cyclic {data.cycles===1 ? "group" : "groups"}</span>}
        {!props.embedded && fitScale < 0.99 && (
          <GammaButton
            size="sm"
            variant="quiet"
            className={styles.scaleToggle}
            aria-label={scaleMode === "fit" ? "Switch topology to 100% scale" : "Fit full topology to view"}
            onClick={() => setScaleMode(mode => mode === "fit" ? "actual" : "fit")}
          >
            {scaleMode === "fit" ? <><Maximize2 size={11} aria-hidden="true"/> Fit {Math.round(fitScale * 100)}%</> : <><Minimize2 size={11} aria-hidden="true"/> 100%</>}
          </GammaButton>
        )}
      </span>
    </div>
    {data.nodes.length ? <>
      <PipelineViewport width={data.width} height={data.height} embedded={props.embedded} scaleMode={scaleMode} onFitScaleChange={setFitScale}>
        <svg width={data.width} height={data.height} aria-hidden="true">
          <defs>
            {uniqueColors.map((color, idx) => (
              <marker key={idx} id={`${arrowId}-${idx}`} markerUnits="userSpaceOnUse" markerWidth="9" markerHeight="8" refX="7.6" refY="4" orient="auto">
                <path d="M0.6,0.9 L8.2,4 L0.6,7.1 z" fill={color}/>
              </marker>
            ))}
          </defs>
          {(() => {
            const placedPills: { x1: number; y1: number; x2: number; y2: number }[] = []
            const cubicAt = (x0: number, y0: number, cx1: number, cy1: number, cx2: number, cy2: number, x3: number, y3: number, t: number) => {
              const u = 1 - t
              const uu = u * u, tt = t * t
              return {
                x: uu * u * x0 + 3 * uu * t * cx1 + 3 * u * tt * cx2 + tt * t * x3,
                y: uu * u * y0 + 3 * uu * t * cy1 + 3 * u * tt * cy2 + tt * t * y3,
              }
            }
            const pickLabelPos = (x0: number, y0: number, cx1: number, cy1: number, cx2: number, cy2: number, x3: number, y3: number, pillWidth: number, selfLoop: boolean) => {
              if (selfLoop) return { x: x0 + 44, y: y0 }
              const candidates = [0.5, 0.28, 0.72, 0.22, 0.78]
              const halfW = pillWidth / 2 + 4
              const halfH = 12
              for (const t of candidates) {
                const pt = cubicAt(x0, y0, cx1, cy1, cx2, cy2, x3, y3, t)
                const box = { x1: pt.x - halfW, y1: pt.y - halfH, x2: pt.x + halfW, y2: pt.y + halfH }
                const collides = placedPills.some(other => box.x1 < other.x2 && box.x2 > other.x1 && box.y1 < other.y2 && box.y2 > other.y1)
                if (!collides) {
                  placedPills.push(box)
                  return pt
                }
              }
              const fallback = cubicAt(x0, y0, cx1, cy1, cx2, cy2, x3, y3, 0.5)
              placedPills.push({ x1: fallback.x - halfW, y1: fallback.y - halfH, x2: fallback.x + halfW, y2: fallback.y + halfH })
              return fallback
            }
            return data.edges.map((edge, idx) => {
              const source=nodeById.get(edge.source)!,target=nodeById.get(edge.target)!
              const x=source.x+164, y=source.y+31, tx=target.x, ty=target.y+31
              const selfLoop = edge.source === edge.target
              const spanX = Math.max(42, Math.abs(tx - x))
              const curvePull = Math.min(82, spanX * 0.46)
              const endX = tx - 4
              const path = selfLoop
                ? `M${x},${y-12} C${x+48},${y-34} ${x+48},${y+34} ${x},${y+12}`
                : `M${x},${y} C${x+curvePull},${y} ${endX-curvePull},${ty} ${endX},${ty}`
              const color = edgeColors[idx]
              const mag = Math.abs(edge.value ?? edge.observations)
              const ratio = Math.min(1, mag / maxEdgeVal)
              const weight = pipelineStyle === "flow" ? 1.8 + ratio * 3.0 : pipelineStyle === "compact" ? 1.4 : 2
              const pillText = config.value && edge.value !== null ? formatVal(edge.value) : `${edge.observations}`
              const pillWidth = Math.max(36, pillText.length * 6.1 + 14)
              const labelPos = pipelineStyle === "flow"
                ? pickLabelPos(x, y, x + curvePull, y, endX - curvePull, ty, endX, ty, pillWidth, selfLoop)
                : { x: (x + tx) / 2, y: (y + ty) / 2 }
              const isHighlighted = !hoveredNode || edge.source === hoveredNode || edge.target === hoveredNode
              const isFocusedEdge = Boolean(hoveredNode && (edge.source === hoveredNode || edge.target === hoveredNode))
              const flowSeconds = Number((2.55 - ratio * 1.35).toFixed(2))
              const particleSeconds = Number((3.1 - ratio * 1.45).toFixed(2))
              return <g key={edge.key} style={{opacity: isHighlighted ? 1 : 0.22, transition: "opacity 180ms ease"}}>
                {pipelineStyle === "flow" && (
                  <path d={path} fill="none" stroke={color} strokeWidth={weight + 5.5} strokeLinecap="round" strokeOpacity={isFocusedEdge ? 0.22 : 0.1} />
                )}
                <path d={path} fill="none" className={styles.connection}
                  stroke={color} strokeWidth={isFocusedEdge ? weight + 0.65 : weight}
                  strokeOpacity={pipelineStyle === "flow" ? 0.48 : 0.85}
                  strokeDasharray={source.cyclic&&target.cyclic ? "5 4" : undefined}
                  markerEnd={`url(#${markerIdFor(color)})`}/>
                {pipelineStyle === "flow" && !source.cyclic && (
                  <path d={path} fill="none" className={styles.flowStream}
                    stroke={color} strokeWidth={Math.max(1.5, weight * 0.78)}
                    strokeLinecap="round"
                    style={{"--flow-duration": `${flowSeconds}s`} as CSSProperties}
                  />
                )}
                {pipelineStyle === "flow" && !props.embedded && (
                  <>
                    <circle r={isFocusedEdge ? 3.1 : 2.5} fill={color} className={styles.flowParticle}>
                      <animateMotion dur={`${particleSeconds}s`} repeatCount="indefinite" path={path} />
                    </circle>
                    {ratio >= 0.45 && (
                      <circle r={2.1} fill={color} opacity={0.75} className={styles.flowParticle}>
                        <animateMotion dur={`${particleSeconds}s`} begin={`${(particleSeconds / 2).toFixed(2)}s`} repeatCount="indefinite" path={path} />
                      </circle>
                    )}
                  </>
                )}
                <circle cx={x} cy={y} r={3} className={styles.portDot} stroke={color} />
                <circle cx={tx} cy={ty} r={3} className={styles.portDot} stroke={color} />
                {pipelineStyle === "flow" && (
                  <g transform={`translate(${labelPos.x}, ${labelPos.y})`}>
                    <rect x={-pillWidth / 2} y={-9.5} width={pillWidth} height={19} rx={9.5} className={styles.edgePillBg} stroke={color} />
                    <text textAnchor="middle" dy="0.34em" className={styles.edgePillText}>{pillText}</text>
                  </g>
                )}
              </g>
            })
          })()}
        </svg>
        {data.nodes.map((node, nodeIdx) => {
          const accent = toneColor(statusTone(node.status)) ?? (palette ? seriesSlot(nodeIdx % 6, palette) : "var(--gamma-chart-2)")
          const nodeContext: DrilldownContext = {series:node.id,value:null,labels:{node:node.id}}
          const dimmed = connectedNodes !== null && !connectedNodes.has(node.id)
          const volume = config.value ? (node.inboundTotal ?? node.outboundTotal) : null
          const tone = statusTone(node.status)
          return <div key={node.id} className={styles.node} data-dimmed={dimmed || undefined} data-tone={tone}
            style={{left:node.x,top:node.y,"--node-accent":accent} as CSSProperties}
            onPointerEnter={() => setHoveredNode(node.id)}
            onPointerLeave={() => setHoveredNode(current => current === node.id ? null : current)}
          >
            <Inspect props={props} selectOnFocus={false} avoidWidget={false} options={tooltipOpts} observationKey={`stage:${node.id}`} className={styles.nodeTrigger} label={`Inspect stage ${node.id}`} context={nodeContext}
              details={<TopologyNodeTooltip node={node} widget={widget} context={nodeContext} accent={accent} hasValue={Boolean(config.value)} unit={unit} formatValue={formatVal} />}>
              <span className={styles.nodeHeader}>
                <i data-tone={tone} style={palette ? {background: accent} : undefined} aria-hidden="true"/>
                <span>{node.id}</span>
                {hasDrilldowns && <ArrowUpRight size={12} className={styles.nodeDrillIcon} aria-hidden="true"/>}
              </span>
              <div className={styles.nodeMetaRow}>
                <small className={styles.nodeVolume}>
                  {volume !== null ? `${formatVal(volume)}` : `${node.incoming} in · ${node.outgoing} out`}
                  {node.cyclic ? " · Cycle" : ""}
                </small>
                {node.latencyMs !== null && (
                  <span className={styles.nodeLatencyPill} data-tone={node.latencyMs >= 180 ? "warning" : "neutral"}>
                    {Math.round(node.latencyMs)} ms
                  </span>
                )}
              </div>
            </Inspect>
          </div>
        })}
      </PipelineViewport>
      <details className={styles.edgeDisclosure}><summary>Connections · {data.edges.length}</summary><div className={styles.edgeList} role="region" aria-label="Connection observations" tabIndex={props.embedded ? undefined : 0}>
        {data.edges.map((edge, idx) => <Inspect key={edge.key} props={props} options={tooltipOpts} label={`Inspect connection ${edge.source} to ${edge.target}: ${config.value ? formatVal(edge.value) : `${edge.observations} observations`}`} context={edge.context} className={styles.edgeRow}
          details={<TopologyEdgeTooltip edge={edge} widget={widget} accent={edgeColors[idx]} hasValue={Boolean(config.value)} unit={unit} formatValue={formatVal} />}>
          <span className={styles.name}>{edge.source}<span className={styles.muted}> → </span>{edge.target}</span>
          <span className={styles.value}>{config.value ? formatVal(edge.value) : `${edge.observations} records`}</span>
          {edge.status&&<Status value={edge.status}/>}
        </Inspect>)}
      </div></details>
    </> : <EmptyState/>}
    <Notes result={result} truncated={data.frame.truncated}>{data.invalid>0&&<span>{data.invalid} records have missing or invalid stage names</span>}{data.merged>0&&<span>{data.merged} duplicate connections combined</span>}{(data.omittedNodes>0||data.omittedEdges>0)&&<span>Display limit: {data.omittedNodes} stages and {data.omittedEdges} connections omitted</span>}</Notes>
  </div>
}

export function IncidentCalendar(props: WidgetRendererProps) {
  const {widget, result} = props
  const { resolvedTheme } = useInsightsTheme()
  const config = useMemo(() => incidentCalendarConfig.parse(widget.config ?? {}), [widget.config])
  const data = useMemo(() => result.records ? buildIncidentCalendar(result.records, config) : undefined, [result.records, config])
  if (!data) return <EmptyState/>
  const unit = widget.unit || data.valueUnit, decimals = widget.options?.decimals
  const thresholds = widget.options?.thresholds ?? []
  const colorRamp = widget.options?.colorRamp
  const useThresholds = config.colorMode === "thresholds" || (thresholds.length > 0 && !colorRamp)
  const thresholdBounds = formatBounds(thresholds.map(threshold => threshold.value), unit === "percent" ? "%" : unit, decimals, thresholds.map(threshold => threshold.value));
  const thresholdLabel = (threshold: typeof thresholds[number], index: number) => threshold.label || (index === 0 ? thresholds.length === 1 ? "All values" : `Below ${thresholdBounds[1]}` : `≥ ${thresholdBounds[index]}`)
  const dayTitle = widget.options?.tooltipTitle?.trim();
  const dayMetric = (value: number | null) => metric(value, widget.options?.tooltipShowUnit === false ? "" : unit, widget.options?.tooltipDecimals ?? decimals);
  const valueCaption = (fallback: string) => widget.options?.tooltipValueLabel?.trim() || fallback;
  return <div className={styles.wrapper} data-operational-chart="incident-calendar">
    <div className={styles.caption}><span>{config.aggregation === "count" ? "Record count" : `${config.aggregation === "sum" ? "Sum" : "Maximum"} per day`}</span><span>UTC calendar days</span></div>
    {data.months.length ? <div className={styles.calendarScroll}><div className={styles.months}>
      {data.months.map(month => <section key={month.key} className={styles.month} aria-label={month.label}><h4>{month.label}</h4>
        <div className={styles.weekdays} aria-hidden="true">{["Mon","Tue","Wed","Thu","Fri","Sat","Sun"].map(day=><span key={day}>{day}</span>)}</div>
        <div className={styles.days}>
          {Array.from({length:month.offset},(_,index)=><span key={`blank-${index}`} aria-hidden="true"/>)}
          {month.days.map(day=>{
            const threshold = useThresholds && day.value !== null ? thresholdForValue(day.value, thresholds) : undefined
            const dayThreshold = threshold ? thresholdLabel(threshold, thresholds.indexOf(threshold)) : "Unmapped value"
            const ratio = day.value === null ? 0 : Math.max(0.12, Math.min(1, Math.abs(day.value) / Math.max(1, data.max)))
            const rampFill = !useThresholds && colorRamp && day.observations > 0 && day.value !== null ? sampleDensityHex(colorRamp, ratio, resolvedTheme) : undefined
            const dayStyle: CSSProperties = {
              "--day-strength": day.value === null ? 0 : 0.14 + ratio * 0.42,
              ...(threshold ? { "--day-color": thresholdPaint(threshold) } : {}),
              ...(useThresholds && !threshold ? { "--day-strength": 0 } : {}),
              ...(rampFill ? { background: rampFill, color: readableTextColor(rampFill), borderColor: rampFill } : {}),
            } as CSSProperties
            return <div key={day.date} className={styles.day} data-observed={day.observations>0} data-missing={day.value===null} data-unknown={useThresholds && day.observations>0 && !threshold || undefined} data-threshold={threshold?.label || (threshold ? String(threshold.value) : undefined)} style={dayStyle}>
              <Inspect props={props} observationKey={day.date} label={`${day.date}: ${day.observations ? metric(day.value, unit, decimals) : "No observations"}${day.observations && useThresholds ? ` · ${day.value === null ? "Unknown value" : dayThreshold}` : ""}`} context={day.context} className={styles.dayTrigger}
                details={<Detail title={dayTitle || `${day.date} · UTC`}><Fact label={valueCaption(config.aggregation === "count" ? "Record count" : config.aggregation === "sum" ? "Sum of recorded values" : "Maximum recorded value")}>{day.observations ? dayMetric(day.value) : "No observations"}</Fact>{day.observations>0&&useThresholds&&<Fact label="Threshold">{day.value === null ? "Unknown value" : dayThreshold}</Fact>}<Fact label="Source records">{day.observations}</Fact>{day.labels.length>0&&<span>{day.labels.join(" · ")}</span>}{day.status&&<Status value={day.status}/>}<span>{day.observations ? "Aggregated from records in this UTC day." : "No source records for this day; this is not a healthy or zero observation."}</span></Detail>}>
                <span>{Number(day.date.slice(-2))}</span>{day.observations>0&&<i aria-hidden="true"/>}
              </Inspect>
            </div>
          })}
        </div>
      </section>)}
    </div></div> : <EmptyState/>}
    {widget.options?.showLegend!==false&&data.months.length>0&&<div className={styles.calendarLegend}><span><i className={styles.missingSwatch}/>No observations</span>{useThresholds ? <><span><i className={styles.unknownSwatch}/>Unknown or unmapped value</span>{thresholds.map((threshold,index)=><span key={index}><i className={styles.thresholdSwatch} style={{"--day-color":thresholdPaint(threshold)} as CSSProperties}/>{thresholdLabel(threshold,index)}</span>)}</> : <><span><i className={styles.recordedSwatch} style={colorRamp ? { background: densityRampGradient(colorRamp, resolvedTheme), width: 32, border: 0 } : undefined}/>Recorded day</span><span>Color intensity: absolute {config.aggregation === "count" ? "count" : config.aggregation}</span></>}</div>}
    <Notes result={result} truncated={data.frame.truncated}>{data.invalid>0&&<span>{data.invalid} records have missing or invalid dates</span>}{data.outside>0&&<span>{data.outside} observations are outside the displayed months</span>}</Notes>
  </div>
}
