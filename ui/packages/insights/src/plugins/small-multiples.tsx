"use client";

import { NO_DATA } from "../benign-states";
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent, type PointerEvent } from "react";
import { z } from "zod";
import { EmptyState, MetricDetails, ObservationTooltip } from "../chart-renderers";
import { eventsAt, useAnnotationEvents } from "../annotation-events";
import { useChartCursor, useChartCursorPublisher } from "../chart-cursor";
import { useDashboardWindow } from "../dashboard-window";
import { EventTicks } from "../event-ticks";
import { InspectorEvents } from "../inspector-events";
import { formatSharedScale } from "../units";
import { downsamplePoints, formatMetric, formatTimeTick, latestPoint, seriesName, type Point, type Series } from "../chart-data";
import { validTimestamp } from "../widget-context";
import { truncationNote } from "../truncation";
import { compactSeriesLabels } from "../series-display";
import { widgetSeriesColors } from "../series-colors";
import { useObservationOwner } from "../observation-owner";
import { readTooltipPlacement } from "../tooltip-position";
import { TooltipSubWidget } from "../tooltip-widgets";
import { useEmbeddedWidget } from "../widget-presentation";
import { getWidgetDefinition, registerWidgetPlugin, type WidgetRendererProps } from "../widget-registry";
import { Grid2X2 } from "lucide-react";
import type { QueryResult, Widget } from "../schema";
import styles from "./small-multiples.module.css";
import { WidgetFooterActions } from "../widget-footer";
import { seriesShown } from "../benign-states";

const configSchema = z.strictObject({ maxSeries: z.number().int().min(1).max(12).optional(), columns: z.number().int().min(1).max(6).optional(), maxPoints: z.number().int().min(8).max(240).optional() });
const left = 2, right = 598, top = 8, bottom = 92;
type Domains = { start: number; end: number; min: number; max: number };

/** Shared axes derive from every returned observation and optional authoritative dashboard bounds, never array indices. */
export function smallMultiplesDomains(
  series: readonly Series[],
  options: Widget["options"],
  authoritative?: { start?: number; end?: number },
): Domains | undefined {
  let start = Infinity, end = -Infinity, min = Infinity, max = -Infinity;
  for (const entry of series) for (const point of entry.points) {
    if (!validTimestamp(point.timestamp)) continue;
    start = Math.min(start, point.timestamp); end = Math.max(end, point.timestamp);
    if (typeof point.value === "number" && Number.isFinite(point.value)) { min = Math.min(min, point.value); max = Math.max(max, point.value); }
  }
  if (authoritative?.start !== undefined && Number.isFinite(authoritative.start) &&
      authoritative?.end !== undefined && Number.isFinite(authoritative.end) &&
      authoritative.end > authoritative.start) {
    start = Number.isFinite(start) ? Math.min(start, authoritative.start) : authoritative.start;
    end = Number.isFinite(end) ? Math.max(end, authoritative.end) : authoritative.end;
  }
  if (!Number.isFinite(start)) return;
  if (!Number.isFinite(min)) { min = 0; max = 1; }
  min = options?.min ?? min; max = options?.max ?? max;
  if (min >= max) { if (options?.min !== undefined) max = min + Math.max(1, Math.abs(min) * .1); else min = max - Math.max(1, Math.abs(max) * .1); }
  if (start === end) end = start + 1;
  return { start, end, min, max };
}
function coordinates(point: Point, domain: Domains) {
  const x = left + (point.timestamp - domain.start) / (domain.end - domain.start) * (right - left);
  const y = typeof point.value === "number" && Number.isFinite(point.value) ? bottom - (point.value - domain.min) / (domain.max - domain.min) * (bottom - top) : undefined;
  return { x, y };
}
export function smallMultiplesPath(points: readonly Point[], domain: Domains) {
  let drawing = false;
  return points.map(point => {
    const { x, y } = coordinates(point, domain);
    if (y === undefined) { drawing = false; return ""; }
    const command = drawing ? "L" : "M"; drawing = true;
    return `${command}${x.toFixed(2)},${y.toFixed(2)}`;
  }).filter(Boolean).join(" ");
}
export function smallMultiplesAreaPath(points: readonly Point[], domain: Domains) {
  const segments: string[] = [];
  let run: { x: number; y: number }[] = [];
  const flush = () => {
    if (run.length < 2) { run = []; return; }
    const first = run[0], last = run[run.length - 1];
    segments.push(
      `M${first.x.toFixed(2)},${bottom.toFixed(2)} ` +
      run.map(pt => `L${pt.x.toFixed(2)},${pt.y.toFixed(2)}`).join(" ") +
      ` L${last.x.toFixed(2)},${bottom.toFixed(2)} Z`
    );
    run = [];
  };
  for (const point of points) {
    const { x, y } = coordinates(point, domain);
    if (y === undefined) flush();
    else run.push({ x, y });
  }
  flush();
  return segments.join(" ");
}
export function smallMultipleStats(points: readonly Point[], selectedIndex?: number) {
  let min = Infinity, max = -Infinity, sum = 0, count = 0;
  for (const point of points) {
    if (typeof point.value === "number" && Number.isFinite(point.value)) {
      min = Math.min(min, point.value);
      max = Math.max(max, point.value);
      sum += point.value;
      count++;
    }
  }
  if (!count) return undefined;
  let prevValue: number | undefined;
  if (selectedIndex !== undefined) {
    for (let i = selectedIndex - 1; i >= 0; i--) {
      const candidate = points[i]?.value;
      if (typeof candidate === "number" && Number.isFinite(candidate)) { prevValue = candidate; break; }
    }
  }
  return { min, max, avg: sum / count, count, prevValue };
}

function SmallMultiple({ entry, index, color, displayName, domain, widget, result, maxPoints, interactive, detailsEnabled, onContextChange }: { entry: Series; index: number; color: string; displayName: string; domain: Domains; widget: Widget; result: QueryResult; maxPoints: number; interactive: boolean; detailsEnabled: boolean; onContextChange: WidgetRendererProps["onContextChange"] }) {
  const points = useMemo(() => downsamplePoints(entry.points, maxPoints), [entry.points, maxPoints]);
  const name = seriesName(entry, index), latest = latestPoint(entry);
  const id = useId();
  const sharedCursor = useChartCursor();
  const cursorPublisher = useChartCursorPublisher();
  const cursorSource = `${widget.id}:multiple:${index}`;
  // Key selection by exact Unix ms timestamp (never array index) so refreshes/re-sampling preserve timestamp semantics.
  const owner = useObservationOwner({ enabled: interactive, retention: { revision: result } });
  const current = owner.active;
  const selectedTimestamp = current ? Number(current.key) : undefined;
  const selectedIndex = selectedTimestamp !== undefined ? points.findIndex(p => p.timestamp === selectedTimestamp) : -1;
  const selected = selectedIndex >= 0 ? points[selectedIndex] : undefined;
  useEffect(() => {
    if (!interactive) return;
    if (selected) cursorPublisher.publish(cursorSource, selected.timestamp, current?.pinned ?? false);
    else cursorPublisher.clear(cursorSource);
    return () => cursorPublisher.clear(cursorSource);
  }, [interactive, selected, current?.pinned, cursorPublisher, cursorSource]);
  // Event ticks mark the panel's time, and the pinned sample names the events that cover its time.
  const eventData = useAnnotationEvents();
  const eventTolerance = points.length > 1 ? Math.abs(points[1].timestamp - points[0].timestamp) / 2 : 0;
  const pointAt = (event: PointerEvent<SVGSVGElement>) => {
    const bounds = event.currentTarget.getBoundingClientRect();
    if (!bounds.width || !points.length) return undefined;
    const x = (event.clientX - bounds.left) / bounds.width * 600;
    if (x < left || x > right) return undefined;
    const timestamp = domain.start + (x - left) / (right - left) * (domain.end - domain.start);
    if (timestamp < points[0].timestamp || timestamp > points[points.length - 1].timestamp) return undefined;
    return points.reduce((nearest, point, i) => Math.abs(point.timestamp - timestamp) < Math.abs(points[nearest].timestamp - timestamp) ? i : nearest, 0);
  };
  const select = (pointIndex: number, anchor: SVGSVGElement) => {
    const point = points[pointIndex]; if (!point) return;
    onContextChange?.({ labels: entry.labels, series: name, value: typeof point.value === "number" && Number.isFinite(point.value) ? point.value : null });
    owner.toggle(String(point.timestamp), anchor);
  };
  const onKey = (event: KeyboardEvent<SVGSVGElement>) => {
    const position = selectedIndex >= 0 ? selectedIndex : Math.max(0, points.length - 1);
    if (event.key === "ArrowRight" || event.key === "ArrowLeft") {
      event.preventDefault(); const next = Math.max(0, Math.min(points.length - 1, position + (event.key === "ArrowRight" ? 1 : -1)));
      const nextPoint = points[next];
      if (!nextPoint) return;
      const key = String(nextPoint.timestamp);
      if (current?.pinned) owner.pin(key, event.currentTarget); else owner.preview(key, event.currentTarget);
    } else if (event.key === "Enter" || event.key === " ") { event.preventDefault(); select(position, event.currentTarget); }
  };
  const path = smallMultiplesPath(points, domain), coordinatesOfSelected = selected ? coordinates(selected, domain) : undefined;
  const externalCursorX = !selected && interactive && sharedCursor && sharedCursor.timestamp >= domain.start && sharedCursor.timestamp <= domain.end
    ? coordinates({ timestamp: sharedCursor.timestamp, value: null }, domain).x
    : undefined;
  const showArea = widget.options?.display === "area";
  const areaPath = showArea ? smallMultiplesAreaPath(points, domain) : "";
  const fillOpacity = Math.max(0.06, Math.min(0.42, widget.options?.fillOpacity ?? 0.2));
  const stats = useMemo(() => smallMultipleStats(points, selectedIndex >= 0 ? selectedIndex : undefined), [points, selectedIndex]);
  // A singleton observation has no line segment; draw it explicitly without
  // connecting it across missing samples.
  const isolated = points.flatMap((point, pointIndex) => {
    if (typeof point.value !== "number" || !Number.isFinite(point.value)) return [];
    const hasValue = (other: Point | undefined) => typeof other?.value === "number" && Number.isFinite(other.value);
    return !hasValue(points[pointIndex - 1]) && !hasValue(points[pointIndex + 1]) ? [coordinates(point, domain)] : [];
  });
  // Both extremes share one scale and reading precision, so the pair compares in one unit. Authored decimals stay exact.
  const [topLabel, bottomLabel] = formatSharedScale([domain.max, domain.min], widget.unit, { decimals: widget.options?.decimals });
  const selectedNumeric = typeof selected?.value === "number" && Number.isFinite(selected.value) ? selected.value : undefined;
  const stepDelta = selectedNumeric !== undefined && stats?.prevValue !== undefined ? selectedNumeric - stats.prevValue : undefined;
  return <section className={styles.panel} data-multiple-series={name} data-multiple-active={current ? "true" : undefined} style={{ "--multiple-color": color } as CSSProperties}>
    <div className={styles.heading}><span className={styles.name} title={name} aria-label={name}>{displayName}</span><span className={styles.value}>{latest ? formatMetric(latest.value, widget.unit, false, widget.options?.decimals) : NO_DATA}</span></div>
    <div className={styles.plotLayout}><div className={styles.yAxis} aria-hidden="true"><span>{topLabel}</span><span>{bottomLabel}</span></div>
    <svg className={styles.plot} viewBox="0 0 600 100" preserveAspectRatio="none" role="group" aria-label={`${name} trend. Shared scales.${interactive && points.length ? " Arrow keys inspect samples; Enter pins." : ""}`} aria-describedby={detailsEnabled && selected ? id : undefined} tabIndex={interactive && points.length ? 0 : undefined}
      data-domain-start={domain.start} data-domain-end={domain.end} data-domain-min={domain.min} data-domain-max={domain.max}
      onFocus={event => { const last = points[points.length - 1]; if (last) owner.engage(String(last.timestamp), event.currentTarget, "focus"); }}
      onBlur={event => owner.leave(event.currentTarget, "focus")} onKeyDown={onKey}
      onPointerMove={event => { if (event.pointerType === "touch") return; const point = pointAt(event); if (point !== undefined) owner.engage(String(points[point].timestamp), event.currentTarget, "pointer"); else owner.leave(event.currentTarget, "pointer"); }}
      onPointerLeave={event => owner.leave(event.currentTarget, "pointer")} onClick={event => { const point = pointAt(event as unknown as PointerEvent<SVGSVGElement>); if (point !== undefined) select(point, event.currentTarget); }}>
      <defs>
        <clipPath id={`${id}-plot`}><rect x={left} y={top} width={right-left} height={bottom-top} /></clipPath>
        {showArea && <linearGradient id={`${id}-fill`} x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stopColor={color} stopOpacity={fillOpacity} /><stop offset="100%" stopColor={color} stopOpacity={0.02} /></linearGradient>}
      </defs>
      {widget.options?.showGrid !== false && [top, (top + bottom) / 2, bottom].map(y => <line key={y} x1={left} x2={right} y1={y} y2={y} className={styles.gridLine} />)}
      <g clipPath={`url(#${id}-plot)`}>
        {showArea && areaPath && <path d={areaPath} fill={`url(#${id}-fill)`} data-multiple-area="true" />}
        <path d={path} className={styles.line} stroke={color} data-multiple-path="true" />
        {isolated.map(({x,y}, pointIndex) => <circle key={pointIndex} cx={x} cy={y} r="3" fill={color} className={styles.point} data-isolated-sample="true" />)}
        {coordinatesOfSelected !== undefined && <line x1={coordinatesOfSelected.x} x2={coordinatesOfSelected.x} y1={top} y2={bottom} stroke={color} className={styles.crosshair} data-multiple-crosshair="true" />}
        {externalCursorX !== undefined && <line x1={externalCursorX} x2={externalCursorX} y1={top} y2={bottom} stroke="var(--gamma-muted)" strokeDasharray="3 2" className={styles.crosshair} data-chart-cursor-time={sharedCursor!.timestamp} data-chart-cursor-source={sharedCursor!.source} />}
        {coordinatesOfSelected?.y !== undefined && <><circle cx={coordinatesOfSelected.x} cy={coordinatesOfSelected.y} r="6" fill={color} fillOpacity={0.22} className={styles.pointHalo} /><circle cx={coordinatesOfSelected.x} cy={coordinatesOfSelected.y} r="3.5" fill={color} className={styles.point} /></>}
      </g>
      {eventData.events.length > 0 && <EventTicks events={eventData.events} range={domain} x={timestamp => coordinates({ timestamp, value: null }, domain).x} top={top} bottom={bottom} />}
    </svg>
    <div className={styles.xAxis} aria-hidden="true"><span>{formatTimeTick(domain.start, domain.end - domain.start)}</span><span>{formatTimeTick(domain.end, domain.end - domain.start)}</span></div></div>
    {detailsEnabled && current && selected && <ObservationTooltip id={id} anchor={current.anchor} avoidWidget pinned={current.pinned} options={readTooltipPlacement(widget.options)} onDismiss={owner.dismiss} onEnter={owner.panelEnter} onLeave={owner.panelLeave}>
      <MetricDetails widget={widget} series={entry} index={index} point={selected} unit={widget.unit} decimals={widget.options?.decimals} description="Recorded sample">
        {stats && <div className={styles.tooltipSummary} data-multiple-summary="true">
          <span>Peak <b>{formatMetric(stats.max, widget.unit, false, widget.options?.decimals)}</b></span>
          <span>Avg <b>{formatMetric(stats.avg, widget.unit, false, widget.options?.decimals)}</b></span>
          {stepDelta !== undefined && <span data-delta-sign={stepDelta > 0 ? "up" : stepDelta < 0 ? "down" : "flat"}>{stepDelta > 0 ? "+" : ""}{formatMetric(stepDelta, widget.unit, false, widget.options?.decimals)} vs prev</span>}
        </div>}
      </MetricDetails>
      <InspectorEvents events={eventsAt(eventData.events, selected.timestamp, eventTolerance)} />
      {widget.options?.tooltipView && (
        <TooltipSubWidget
          view={widget.options.tooltipView}
          series={entry}
          seriesIndex={index}
          point={selected}
          unit={widget.unit}
          color={color}
        />
      )}
    </ObservationTooltip>}
  </section>;
}

export function SmallMultiples({ widget, result, embedded, onContextChange }: WidgetRendererProps) {
  const config = configSchema.parse(widget.config ?? {}), parentEmbedded = useEmbeddedWidget();
  const { rangeStart, rangeEnd } = useDashboardWindow();
  const series = useMemo(() => (result.series ?? []).slice(0, config.maxSeries ?? 6), [result.series, config.maxSeries]);
  // Colours come from every returned series, so a panel keeps its colour whatever maxSeries shows.
  const colors = useMemo(() => widgetSeriesColors(result.series ?? [], widget), [result.series, widget]);
  // Resolve names against all returned peers, not just visible panels, so an
  // omitted series cannot make a shortened identity ambiguous.
  const displayNames = useMemo(() => compactSeriesLabels(result.series ?? []), [result.series]);
  const domain = useMemo(
    () => smallMultiplesDomains(series, widget.options, embedded || parentEmbedded ? undefined : { start: rangeStart, end: rangeEnd }),
    [series, widget.options, embedded, parentEmbedded, rangeStart, rangeEnd],
  );
  const scroll = useRef<HTMLDivElement>(null), grid = useRef<HTMLDivElement>(null), overflowId = useId();
  const [overflow, setOverflow] = useState(false);
  useLayoutEffect(() => {
    const viewport = scroll.current, content = grid.current;
    if (!viewport || !content) return;
    let frame = 0;
    const measure = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => setOverflow(viewport.scrollHeight > viewport.clientHeight + 1));
    };
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measure);
    observer?.observe(viewport); observer?.observe(content); window.addEventListener("resize", measure); measure();
    return () => { cancelAnimationFrame(frame); observer?.disconnect(); window.removeEventListener("resize", measure); };
  }, [domain, series.length, config.columns]);
  if (!domain || !series.length) return <EmptyState />;
  const interactive = !embedded && !parentEmbedded && (widget.options?.showTooltip !== false || !!onContextChange);
  const detailsEnabled = interactive && widget.options?.showTooltip !== false;
  const scrollKeys = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.target !== event.currentTarget || !["Home", "End", "PageUp", "PageDown"].includes(event.key)) return;
    event.preventDefault();
    const viewport = event.currentTarget, maximum = Math.max(0, viewport.scrollHeight - viewport.clientHeight);
    const next = event.key === "Home" ? 0 : event.key === "End" ? maximum : viewport.scrollTop + (event.key === "PageDown" ? viewport.clientHeight : -viewport.clientHeight);
    viewport.scrollTo({ top: Math.max(0, Math.min(maximum, next)), behavior: "instant" });
  };
  return <div className={styles.root}><div className={styles.scroll} ref={scroll} role="region" aria-label={`${widget.title} trends`} aria-describedby={overflow ? overflowId : undefined} tabIndex={overflow && !embedded && !parentEmbedded ? 0 : undefined} onKeyDown={scrollKeys}>
    <div className={styles.grid} ref={grid} style={{ "--multiple-columns": config.columns ?? 3 } as CSSProperties}>
      {series.map((entry, index) => <SmallMultiple key={index} entry={entry} index={index} color={colors[index].color} displayName={displayNames[index]} domain={domain} widget={widget} result={result} maxPoints={config.maxPoints ?? 120} interactive={interactive} detailsEnabled={detailsEnabled} onContextChange={onContextChange} />)}
    </div></div><div className={styles.footer}><span>Shared time and value scales · latest valid readings</span>{overflow && <span id={overflowId}>Scroll to see all series</span>}{(result.series?.length ?? 0) > series.length && <span>{seriesShown(series.length, result.series?.length ?? 0)}</span>}{truncationNote(result) && <span>{truncationNote(result)}</span>}{!embedded && <WidgetFooterActions widget={widget} inspect={series} />}</div></div>;
}
export function registerSmallMultiplesPlugin() {
  if (!getWidgetDefinition("plugin", "small-multiples")) registerWidgetPlugin({ id: "small-multiples", label: "Small multiples", description: "Compare metric series using shared time and value scales", dataKind: "metrics", render: SmallMultiples,
    defaultConfig: { maxSeries: 6, columns: 3, maxPoints: 120 }, styleControls: ["unit", "decimals", "grid", "tooltips"],
    icon: Grid2X2, capabilities: { colorFallback: "series" },
    configFields: [{ key: "maxSeries", label: "Maximum series", kind: "number", min: 1, max: 12, step: 1 }, { key: "columns", label: "Columns", kind: "number", min: 1, max: 6, step: 1 }, { key: "maxPoints", label: "Maximum plotted samples", kind: "number", min: 8, max: 240, step: 1 }],
    configSchema });
}
