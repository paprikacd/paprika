"use client";

// The time-series renderer. chart-renderers.tsx re-exports it, so existing importers are unchanged.

import { NO_DATA } from "./benign-states";
import { seriesShown } from "./benign-states";
import { memo, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { areaY } from "@tanstack/charts/area";
import { crosshair } from "@tanstack/charts/crosshair";
import { d3Curve } from "@tanstack/charts/d3/shape";
import { focusGroupX, focusNearestX } from "@tanstack/charts/focus";
import { lineY } from "@tanstack/charts/line";
import { decorative } from "@tanstack/charts/mark/decorative";
import { Chart } from "@tanstack/charts/react";
import { scaleLinear } from "@tanstack/charts/scales/linear";
import { defineChart } from "@tanstack/charts/scene";
import { tooltip } from "@tanstack/charts/tooltip";
import type { ChartLinearGradient } from "@tanstack/charts";
import { seriesCurves } from "./chart-kit/series";
import { eventsAt, useAnnotationEvents } from "./annotation-events";
import { findNearestEventHandle, formatEventDuration, layoutEventHandles } from "./chart-event-handles";
import { inheritGammaTheme } from "./gamma/inherit-theme";
import { usePortalContainer } from "./platform/portal-container";
import { WidgetFooterActions } from "./widget-footer";
import { useChartCursor } from "./chart-cursor";
import {
  dateTimeOptions,
  downsamplePoints,
  fittingBandLabel,
  formatMetric,
  formatMetricDetails,
  formatTimeTick,
  fullDateTimeOptions,
  isolatedPlotPoints,
  latestPoint,
  observedRuns,
  plotTimeDomain,
  sampleCadence,
  seriesCoverage,
  seriesName,
  uncoveredIntervals,
  withGapBreaks,
} from "./chart-data";
import { useChartEntrance, useDataPopulation } from "./chart-entrance";
import { calendarTickLabel, calendarTicks, defaultAreaOpacity, horizontalPlotBounds, signedAreaGradient, SINGLE_SERIES_WASH_OPACITY, temporalPosition, visibleBaseline } from "./chart-presentation";
import {
  EMPTY_OPTIONS,
  MAX_SERIES,
  chartYAxisLayout,
  configuredTheme,
  gridDashArray,
  resolveChartDomain,
  responsiveChartTicks,
  themedPortal,
  usePlotSize,
  type Point,
  type Series,
} from "./chart-renderer-shared";
import styles from "./charts.module.css";
import chartStyles from "./time-series-chart.module.css";
import { useDashboardTimeZone } from "./dashboard-time-zone";
import chartEntrance from "./chart-entrance.module.css";
import { useDashboardWindow } from "./dashboard-window";
import type { DrilldownContext } from "./drilldown";
import hatchStyles from "./plot-hatch.module.css";
import { usePlotTooltip } from "./plot-tooltip";
import { useBaseline } from "./baseline-context";
import { InspectorEvents } from "./inspector-events";
import { ArrowUpRight, BellRing, CalendarClock, Layers, LayoutDashboard } from "lucide-react";
import { TagBadge } from "./tag-badge";
import { formatApplicationRef } from "./application-matching";
import { formatFocusWindowShort, resolveEventTargets } from "./incident-focus";
import { useWorkspaceOperations } from "./workspace-events-context";
import type { RecordedEvent } from "./annotation-events";
import { bandSegments, baselineRunsText, seriesBaselines, type BaselinePoint, type SeriesBaseline } from "./baseline";
import { comparisonLabel } from "./stat-comparison";
import type { QueryResult, Widget, WidgetOptions } from "./schema";
import { widgetSeriesColors } from "./series-colors";
import { displaySeriesNames, fallbackIdentityTitle } from "./series-display";
import { alignPriorPeriod, chartMinimumSpan, formatWindowDuration, normalizeTimeWindow, pairRefinedSeries, sameTimeWindow, seriesInWindow, timeWindowExtent, type ObservationWindow } from "./time-window";
import { useTimeWindowBrush, type BrushPoint, type TimeBrushPreview } from "./chart-window-controls";
import { TimeWindowLens } from "./time-window-lens";
import { useTooltipWidgetData } from "./tooltip-widget-data";
import { autoAxisDomain, niceDomain } from "./units";
import { metricContext, selectionContextReason, validTimestamp } from "./widget-context";
import { useRovingLegend } from "./legend-roving";
import { useAppliedFilter } from "./selection-state";
import { thresholdPaint } from "./status";
import { breachBands, breachEmphasisPoints, breachSummary, clampBreaches, timeSeriesBreaches, type BreachLevel, type SeriesBreachInterval } from "./breaches";
import { BreachSummary } from "./breach-summary";
import { useWidgetAttentionContext } from "./widget-attention";
import breachStyles from "./breach.module.css";
import { useWidgetPresentation } from "./widget-presentation";

const CURVES = {
  linear: undefined,
  step: d3Curve(seriesCurves.step),
  monotone: d3Curve(seriesCurves.monotone),
};

/**
 * Guides participate in autoscaling, but explicit axis bounds win: thresholds, reference lines and the zero line all
 * join the domain, so none of them is clipped. An ok base band (a first threshold with status ok, at or below the lowest
 * observed value) is the healthy floor, not a level the data must reach, so it does not widen the axis down to it: an
 * availability base at 0 would otherwise squash the plot. Its guide is not drawn either (see the guide filter below).
 */
export function resolveTimeSeriesDomain(series: Series[], options: WidgetOptions, count = 5): [number, number] | undefined {
  let dataMin = Infinity;
  for (const entry of series) for (const point of entry.points) if (validTimestamp(point.timestamp) && typeof point.value === "number" && Number.isFinite(point.value)) dataMin = Math.min(dataMin, point.value);
  const thresholds = options.thresholds ?? [];
  const baseBand = thresholds.length && thresholds[0].status === "ok" && Number.isFinite(dataMin) && thresholds[0].value <= dataMin ? thresholds[0] : undefined;
  const guides = [
    ...thresholds.filter(threshold => threshold !== baseBand).map(threshold => threshold.value),
    ...(options.referenceLines ?? []).map(reference => reference.value),
    ...(options.showZeroLine ? [0] : []),
  ].filter(value => Number.isFinite(value));
  if (!guides.length) return resolveChartDomain(series, options);
  let observedMin = Infinity, observedMax = -Infinity;
  for (const value of guides) { observedMin = Math.min(observedMin, value); observedMax = Math.max(observedMax, value); }
  for (const entry of series) for (const point of entry.points) if (validTimestamp(point.timestamp) && typeof point.value === "number" && Number.isFinite(point.value)) { observedMin = Math.min(observedMin, point.value); observedMax = Math.max(observedMax, point.value); }
  // The unpadded extent rounds outwards to readable ticks first; the padding then sits outside those ticks.
  const flatPadding = observedMin === observedMax ? Math.max(Math.abs(observedMin) * .05, observedMin === 0 ? .5 : 0) : 0;
  const [roundedLow, roundedHigh] = niceDomain([observedMin - flatPadding, observedMax + flatPadding], count);
  const padding = (roundedHigh - roundedLow) * .05;
  // Data and guides that are all non-negative keep a zero floor rather than a padded negative axis.
  let min = observedMin >= 0 ? Math.max(0, roundedLow - padding) : roundedLow - padding;
  let max = roundedHigh + padding;
  if (options.min !== undefined) min = options.min;
  if (options.max !== undefined) max = options.max;
  if (min >= max) {
    if (options.min !== undefined && options.max === undefined) max = min + Math.max(1, Math.abs(min) * .1);
    else if (options.max !== undefined && options.min === undefined) min = max - Math.max(1, Math.abs(max) * .1);
  }
  return [min, max];
}

/**
 * The 2D context that measures band labels. It is probed once, and probed again only when the canvas factory itself is
 * replaced (a polyfill, or a test double), so a measurement never comes from a factory that is no longer in use.
 */
let labelCanvas: { factory: unknown; context: CanvasRenderingContext2D | null } = { factory: undefined, context: null };

/** The width of `text` in a 12px band label of `family`, or undefined where the browser gives no 2D context (happy-dom). */
function measureBandLabel(text: string, family: string): number | undefined {
  const factory = typeof HTMLCanvasElement === "undefined" ? undefined : HTMLCanvasElement.prototype.getContext;
  if (labelCanvas.factory !== factory) {
    let context: CanvasRenderingContext2D | null = null;
    try {
      context = factory ? document.createElement("canvas").getContext("2d") : null;
    } catch {
      // No context from this browser, so the estimate in chart-data.ts stands in.
    }
    labelCanvas = { factory, context };
  }
  const { context } = labelCanvas;
  if (!context) return undefined;
  // The label inherits only the family. Its weight, style and letter spacing are pinned in charts.module.css to match.
  context.font = `400 12px ${family}`;
  return context.measureText(text).width;
}

/** The vertical gridlines' stroke: the chart grid token, with the light theme's value as its fallback. */
const GRIDLINE_STROKE = "var(--gamma-chart-grid, var(--gamma-border, #e4ebed))";

/** The brush's placeholder window when a chart has no time extent. The brush is disabled then, so this only keeps its staleness check defined. */
const NO_WINDOW: ObservationWindow = { start: 0, end: 0 };

/** The drag preview: the span under the pointer, labelled with its start→end range and duration. */
function TimeBrushOverlay({ preview, top, bottom }: { preview: TimeBrushPreview | null; top: number; bottom: number }) {
  if (!preview) return null;
  const left = Math.min(preview.x1, preview.x2), selected = Math.abs(preview.x2 - preview.x1);
  const startMs = Math.min(preview.start, preview.end);
  const endMs = Math.max(preview.start, preview.end);
  const fmtClock = (ms: number) => {
    const d = new Date(ms);
    return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
  };
  const dur = formatWindowDuration(Math.abs(endMs - startMs));
  return (
    <div className={chartStyles.brush} style={{ left, width: Math.max(selected, 2), top, bottom }} data-time-brush-selection aria-hidden="true">
      <span>{fmtClock(startMs)} → {fmtClock(endMs)} · {dur}</span>
    </div>
  );
}

/**
 * Breach bands per level are capped, so a long, noisy series cannot add thousands of plot nodes. Each level keeps its most
 * recent bands, and the footer says how many are not shaded.
 */
const BREACH_BAND_LIMIT = 200;

/** A zoom waits this long before it re-queries, so a drag that is still moving sends one request, not many. */
const REFINE_DEBOUNCE_MS = 300;
/** A baseline band is drawn behind the first three series only; every series still gets its run markers. */
const BASELINE_BANDS = 3;

/**
 * The breach shading: one low-opacity band per breaching stretch, behind the plot. It is memoised on its own props, so a
 * cursor moving over another chart never reaches it.
 */
const BreachBands = memo(function BreachBands({ spans, timeDomain, left, width, top, bottom }: {
  spans: readonly { start: number; end: number; level: BreachLevel }[];
  timeDomain: [number, number];
  left: number;
  width: number;
  top: number;
  bottom: number;
}) {
  return <>{spans.map((span) => {
    const from = temporalPosition(span.start, timeDomain[0], timeDomain[1], left, left + width);
    const to = temporalPosition(span.end, timeDomain[0], timeDomain[1], left, left + width);
    return <span key={`${span.level}-${span.start}`} aria-hidden="true" className={breachStyles.band} data-breach-band data-level={span.level} data-from={span.start} data-to={span.end}
      style={{ left: from, width: Math.max(1.5, to - from), top, bottom }} />;
  })}</>;
});

const EventTooltipHost = memo(function EventTooltipHost({
  anchorRef,
  anchorX,
  anchorY,
  popoverWidth,
  children,
}: {
  anchorRef: { current: HTMLElement | null };
  anchorX: number;
  anchorY: number;
  popoverWidth: number;
  children: ReactNode;
}) {
  const container = usePortalContainer();
  const hostRef = useRef<HTMLDivElement | null>(null);
  const [coords, setCoords] = useState<{ left: number; top: number } | null>(null);

  useLayoutEffect(() => {
    const anchor = anchorRef.current;
    const host = hostRef.current;
    if (!anchor || !host) return;
    const stopTheme = inheritGammaTheme(anchor, host);
    const updatePosition = () => {
      const box = anchor.getBoundingClientRect();
      if (box.width <= 0 || box.height <= 0) return;
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      const panelHeight = host.getBoundingClientRect().height || 170;
      const originX = box.left + anchorX;
      const originY = box.top + anchorY;
      const preferredLeft =
        originX + 14 + popoverWidth <= vw - 12
          ? originX + 14
          : Math.max(12, originX - popoverWidth - 14);
      const left = Math.max(12, Math.min(vw - popoverWidth - 12, preferredLeft));
      const top = Math.max(12, Math.min(vh - panelHeight - 12, originY));
      setCoords({ left, top });
    };
    updatePosition();
    window.addEventListener("scroll", updatePosition, true);
    window.addEventListener("resize", updatePosition);
    return () => {
      stopTheme();
      window.removeEventListener("scroll", updatePosition, true);
      window.removeEventListener("resize", updatePosition);
    };
  }, [anchorRef, anchorX, anchorY, popoverWidth]);

  if (!container) return null;
  return createPortal(
    <div
      ref={hostRef}
      style={{
        position: "fixed",
        left: coords ? coords.left : -9999,
        top: coords ? coords.top : -9999,
        zIndex: 1200,
        pointerEvents: "none",
      }}
    >
      {children}
    </div>,
    container,
  );
});

export function TimeSeriesChart({
  widget,
  series,
  onContextChange,
  onActivate,
}: {
  widget: Widget;
  series: Series[];
  onContextChange?: (context: DrilldownContext) => void;
  onActivate?: (context: DrilldownContext) => void;
}) {
  const { ref, width, height } = usePlotSize();
  // Band labels inherit the plot's font family, so they are measured in it. The family is read once, when the plot mounts.
  const [labelFamily, setLabelFamily] = useState<string>();
  useLayoutEffect(() => {
    if (ref.current) setLabelFamily(getComputedStyle(ref.current).fontFamily || "sans-serif");
  }, [ref]);
  const measureLabel = labelFamily ? (text: string) => measureBandLabel(text, labelFamily) : undefined;
  const [selection, setSelection] = useState<{ source: Series[]; window: ObservationWindow; previous?: QueryResult }>();
  // The full extent a drag or the Compare dialog may select from, and the narrowest window either may commit.
  const { rangeStart, rangeEnd, refine, minStepSeconds, apply } = useDashboardWindow();
  const extent = useMemo(() => timeWindowExtent(series), [series]);
  // A zoom that can re-query may go as narrow as two provider steps, because it samples at its own finer step.
  const minimumSpan = useMemo(() => extent ? chartMinimumSpan(extent, series, !!refine, minStepSeconds) : 1, [series, extent, refine, minStepSeconds]);
  // A dashboard range is re-queried at the dashboard's planned step, so it keeps the unrefined minimum.
  const dashboardMinimumSpan = useMemo(() => extent ? chartMinimumSpan(extent, series, false) : 1, [series, extent]);
  // Query/variable changes must never reuse a range selected from another result.
  const zoom = selection?.source === series ? selection.window : undefined;
  // The refinement sits beside the selection, so the overlay and the Compare dialog never drop it. It applies only to the
  // zoom it was requested for, from this same result.
  const [refinement, setRefinement] = useState<{ source: Series[]; window: ObservationWindow; state: "pending" | "ready" | "failed"; series?: Series[] }>();
  const refinedFor = refinement && zoom && refinement.source === series && sameTimeWindow(refinement.window, zoom) ? refinement : undefined;
  const refined = refinedFor?.state === "ready" ? refinedFor.series : undefined;
  const refineFailed = refinedFor?.state === "failed";
  // The refined result is paired to the dashboard series by identity, so the series count, order and colours never change with the zoom.
  const visibleSeries = useMemo(() => zoom ? seriesInWindow(pairRefinedSeries(series, refined), zoom) : series, [series, zoom, refined]);
  // A zoom re-queries once its drag settles. Changing the zoom, the result or the refine action aborts the request.
  // Keyed on the bounds, not the selection object: an overlay or an equal re-zoom keeps the ready refinement and sends no second request.
  const zoomStart = zoom?.start, zoomEnd = zoom?.end;
  useEffect(() => {
    if (zoomStart === undefined || zoomEnd === undefined || !refine) return;
    const window = { start: zoomStart, end: zoomEnd };
    const controller = new AbortController();
    const timer = setTimeout(() => {
      setRefinement({ source: series, window, state: "pending" });
      refine(window, controller.signal).then(
        (result) => { if (!controller.signal.aborted) setRefinement({ source: series, window, state: "ready", series: result.series ?? [] }); },
        () => { if (!controller.signal.aborted) setRefinement({ source: series, window, state: "failed" }); },
      );
    }, REFINE_DEBOUNCE_MS);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [zoomStart, zoomEnd, series, refine]);
  const previousResult = selection?.previous;
  const prior = useMemo(() => zoom && previousResult ? alignPriorPeriod(series.slice(0, MAX_SERIES), previousResult.series ?? [], zoom) : [], [series, zoom, previousResult]);
  const emptyCurrent = !!zoom && !visibleSeries.slice(0, MAX_SERIES).some(entry => latestPoint(entry));
  const emptyZoom = emptyCurrent && !prior.length;
  const cursor = useChartCursor();
  const eventData = useAnnotationEvents();
  const timeZone = useDashboardTimeZone();
  const detailTimeFormat = useMemo(() => new Intl.DateTimeFormat("en", { ...dateTimeOptions, timeZone }), [timeZone]);
  const timestampFormat = useMemo(() => new Intl.DateTimeFormat("en", { ...fullDateTimeOptions, timeZone }), [timeZone]);
  const { embedded, showAxis, descriptionId } = useWidgetPresentation();
  const entering = useChartEntrance({ disabled: embedded, anchor: ref });
  const updating = useDataPopulation(visibleSeries, { disabled: embedded || entering, anchor: ref });
  const truncated = useTooltipWidgetData()?.result.truncated;
  const associateDescription = useCallback(
    ({ svg }: { svg: SVGSVGElement }) => {
      if (descriptionId) svg.setAttribute("aria-describedby", descriptionId);
    },
    [descriptionId],
  );
  const ticks = responsiveChartTicks(width, height);
  // Without an axis the height sets the count, as the chart always has, so the domain keeps its tick density.
  const yCount = showAxis ? ticks.y : Math.max(2, Math.min(7, Math.floor((height - 16) / 48)));
  const options = widget.options ?? EMPTY_OPTIONS;
  const tooltipEnabled =
    !embedded && options.showTooltip !== false;
  const displayLabels = useMemo(() => displaySeriesNames(visibleSeries.slice(0, MAX_SERIES)), [visibleSeries]);
  // A lone generic series is identified by the widget's authored title; see fallbackIdentityTitle.
  const identityTitle = useMemo(() => fallbackIdentityTitle(widget, visibleSeries), [widget, visibleSeries]);
  const previousIdentityTitle = useMemo(() => fallbackIdentityTitle(widget, prior.map(entry => entry.original)), [widget, prior]);
  // The baseline band. Each plotted series is judged against the tile's earlier window (or its own history for rolling), over the
  // whole result, so a zoom keeps the neighbourhood of its edge samples. Bands and runs are then clipped to the visible window.
  const baseline = useBaseline();
  const baselineOn = !!baseline && !!options.baseline && !embedded;
  const bandWindow = zoom ?? extent ?? undefined;
  const baselines = useMemo<SeriesBaseline[]>(() => {
    if (!baselineOn || !baseline) return [];
    const prior = baseline.state === "ready" ? baseline.prior?.series : undefined;
    const judged = seriesBaselines(series.slice(0, MAX_SERIES), prior, { window: baseline.window, band: baseline.band, offsetMs: baseline.offsetMs, stepMs: baseline.stepMs });
    return judged.map(entry => ({
      ...entry,
      points: bandWindow ? entry.points.filter(point => point.timestamp >= bandWindow.start && point.timestamp <= bandWindow.end) : entry.points,
      runs: bandWindow ? entry.runs.filter(run => run.end >= bandWindow.start && run.start <= bandWindow.end) : entry.runs,
    }));
  }, [baselineOn, baseline, series, bandWindow]);
  const baselineLabel = baseline ? (baseline.window === "rolling" ? "rolling" : comparisonLabel(baseline.window, baseline.span).replace(/^vs /, "")) : "";
  const runClock = useMemo(() => new Intl.DateTimeFormat("en", { hour: "2-digit", minute: "2-digit", hourCycle: "h23", timeZone }), [timeZone]);
  const baselinePoints = useMemo(() => new Map(baselines.map(entry => [entry.index, new Map<number, BaselinePoint>(entry.points.map(point => [point.timestamp, point]))] as const)), [baselines]);
  const eventSpanRef = useRef({ timeSpan: 0, plotWidth: 1 });
  // The pinned observation's extra lines: its band, then the events that cover its time (at most three, critical first).
  const describeBaseline = useCallback((seriesIndex: number, timestamp: number) => {
    const point = baselineOn ? baselinePoints.get(seriesIndex)?.get(timestamp) : undefined;
    const baseCadence = sampleCadence(series[seriesIndex]?.points ?? []) ?? 0;
    const { timeSpan: spanMs, plotWidth: pWidth } = eventSpanRef.current;
    // Match ~16px on screen so hovering close to any event marker along a series line surfaces that event reliably.
    const pixelToleranceMs = spanMs > 0 && pWidth > 0 ? (spanMs / pWidth) * 16 : 0;
    const toleranceMs = Math.max(baseCadence / 2, Math.min(240_000, pixelToleranceMs));
    const events = eventsAt(eventData.events, timestamp, toleranceMs);
    if (!point && !events.length) return null;
    const range = point ? `${formatMetric(point.lower, widget.unit, false, options.decimals)}–${formatMetric(point.upper, widget.unit, false, options.decimals)}` : "";
    return <>
      {point && <div data-baseline-tooltip>{baselineLabel} range: {range}{point.outside ? " · Outside the range" : ""}</div>}
      <InspectorEvents events={events} />
    </>;
  }, [baselineOn, baselinePoints, baselineLabel, eventData.events, series, widget.unit, options.decimals]);
  const [exactDataTimestamp, setExactDataTimestamp] = useState<number | null>(null);
  const dockProvenance = useMemo(() => {
    const first = series[0];
    if (!first) return undefined;
    const valid = first.points.filter((p) => typeof p.value === "number" && Number.isFinite(p.value)).length;
    const cadence = sampleCadence(first.points);
    const span = rangeStart !== undefined && rangeEnd !== undefined && rangeEnd > rangeStart
      ? rangeEnd - rangeStart
      : first.points.length >= 2
        ? first.points[first.points.length - 1].timestamp - first.points[0].timestamp
        : 0;
    const expected = cadence && cadence > 0 && span > 0 ? Math.floor(span / cadence) + 1 : first.points.length;
    return {
      coverage: expected > 0 ? `Window coverage ${valid}/${expected} samples` : undefined,
      source: widget.providerId || undefined,
    };
  }, [series, rangeStart, rangeEnd, widget.providerId]);
  const dockOptions = useMemo(
    () => ({
      onOpenExactData: (timestamp: number) => setExactDataTimestamp(timestamp),
      provenance: dockProvenance,
    }),
    [dockProvenance],
  );
  const plotTooltip = usePlotTooltip(widget, visibleSeries, tooltipEnabled, onContextChange, displayLabels, onActivate, describeBaseline, dockOptions);
  // A legend entry activates its series when the widget has selection bindings. Without them the legend stays a static list.
  const legendActivates = !!onActivate && !!widget.selectionBindings?.length;
  const legendId = useId();
  const legendContexts = useMemo(() => visibleSeries.slice(0, MAX_SERIES).map((entry, index) => metricContext(entry, index)), [visibleSeries]);
  // Each legend context is checked against the same binding rules a selection applies, so a missing label disables its entry.
  const legendReasons = useMemo(() => legendContexts.map(context => selectionContextReason(widget.selectionBindings, context)), [legendContexts, widget.selectionBindings]);
  // Colours are assigned over the whole result, so zooming, hiding and the series cut never recolour a series.
  const seriesColors = useMemo(() => widgetSeriesColors(series, widget), [series, widget]);
  const domain = useMemo(
    () => resolveTimeSeriesDomain([...visibleSeries.slice(0, MAX_SERIES), ...prior.map(entry => entry.shifted)], options, yCount),
    [visibleSeries, prior, options, yCount],
  );
  const previousData = useMemo(() => prior.map(entry => ({ ...entry, color: seriesColors[entry.index].color, points: downsamplePoints(entry.shifted.points), plotPoints: downsamplePoints(withGapBreaks(entry.shifted.points, sampleCadence(entry.shifted.points))) })), [prior, seriesColors]);
  const data = useMemo(
    () =>
      visibleSeries.slice(0, MAX_SERIES).map((entry, index) => {
        const cadence = sampleCadence(entry.points);
        const tag = (point: Point) => ({ ...point, series: seriesName(entry, index), seriesIndex: index });
        // Plot-only: an inferred gap gets a null break so the line ends there. Values, legends and tooltips never see it.
        const plotPoints = downsamplePoints(withGapBreaks(entry.points, cadence)).map(tag);
        let min = Infinity;
        let max = -Infinity;
        let sum = 0;
        let count = 0;
        for (const p of entry.points) {
          if (typeof p.value === "number" && Number.isFinite(p.value)) {
            min = Math.min(min, p.value);
            max = Math.max(max, p.value);
            sum += p.value;
            count += 1;
          }
        }
        return {
          name: seriesName(entry, index),
          latest: latestPoint(entry),
          stats: count > 0 ? { min, max, avg: sum / count } : undefined,
          color: seriesColors[index].color,
          points: downsamplePoints(entry.points).map(tag),
          plotPoints,
          // Observations that no line segment reaches. They get dots of their own.
          dotPoints: isolatedPlotPoints(plotPoints),
        };
      }),
    [visibleSeries, seriesColors],
  );
  const outsideBaseline = baselines.filter(entry => entry.runs.length > 0 && !!data[entry.index]);
  const legendRoving = useRovingLegend(data.length);
  const isApplied = useAppliedFilter();
  // One fill per observed run, so a gap never moves another run's zero line. Runs with the same stops share a gradient.
  // Each fade meets the visible zero line, which is the plot edge nearest zero when the domain excludes zero.
  const zeroBaseline = visibleBaseline(domain);
  const areaFills = useMemo(() => {
    const gradients = new Map<string, ChartLinearGradient>();
    // The default lightens only when three or more series actually draw a fill. Empty or all-null series draw nothing.
    const runs = data.map(entry => observedRuns(entry.plotPoints));
    const filledSeries = runs.filter(entryRuns => entryRuns.length > 0).length;
    // A lone series with no authored display gets a light wash under its line, as the stat sparkline has. It is
    // presentation only: the axis domain still follows the authored display, so the wash never forces zero into view.
    const wash = options.display === undefined && filledSeries === 1;
    const opacity = options.fillOpacity ?? (wash ? SINGLE_SERIES_WASH_OPACITY : defaultAreaOpacity(filledSeries));
    const fills = options.display !== "area" && !wash ? [] : data.flatMap((entry, index) => runs[index].map((points, part) => {
      const gradient = signedAreaGradient("", entry.color, points.map(point => point.value), opacity, zeroBaseline);
      const key = JSON.stringify(gradient.stops);
      if (!gradients.has(key)) gradients.set(key, { ...gradient, id: `area-gradient-${gradients.size}` });
      return { series: index, id: `area-${index}-${part}`, gradientId: gradients.get(key)!.id, points };
    }));
    return { fills, gradients: [...gradients.values()] };
  }, [data, options.display, options.fillOpacity, zeroBaseline]);
  // Coverage comes from every series in the result, not only the plotted ones, so "No samples" is true for the whole
  // result. It is measured on the unsampled points, so downsampling can neither hide nor invent a gap.
  const coverage = useMemo(
    () => series.map((entry) => seriesCoverage(entry.points, sampleCadence(entry.points))),
    [series],
  );
  // The plotted current and prior samples define one time domain. TanStack's x scale, the shared cursor, events,
  // the stale tail and the no-sample bands all map time through it, so every overlay sits on its samples.
  const plottedTimes = [...data, ...previousData].flatMap((entry) =>
    entry.points.length ? [entry.points[0].timestamp, entry.points.at(-1)!.timestamp] : [],
  );
  const dataStart = plottedTimes.length ? Math.min(...plottedTimes) : undefined;
  const dataEnd = plottedTimes.length ? Math.max(...plottedTimes) : undefined;
  // Stale tail: rangeEnd lies beyond the latest observation of any series in the result by more than the limit. It is
  // judged on the unzoomed series and only for a complete result. Without staleAfterSeconds, the limit is two expected
  // intervals. That is a factual "expected samples missing" rule, not a verdict on the source.
  const staleTail = useMemo(() => {
    if (embedded || zoom || truncated || rangeEnd === undefined || !Number.isFinite(rangeEnd)) return undefined;
    const latest = series.flatMap((entry) => {
      const last = latestPoint(entry);
      return last ? [{ entry, last }] : [];
    });
    if (!latest.length) return undefined;
    const at = Math.max(...latest.map((item) => item.last.timestamp));
    // The longest cadence among the series that reported at `at`, so a slow series is not called stale early.
    const cadence = latest.reduce<number | null>((known, item) => {
      const own = item.last.timestamp === at ? sampleCadence(item.entry.points) : null;
      return own === null ? known : Math.max(known ?? 0, own);
    }, null);
    const limit = options.staleAfterSeconds !== undefined ? options.staleAfterSeconds * 1000 : cadence === null ? undefined : 2 * cadence;
    return limit !== undefined && rangeEnd - at > limit ? { from: at, to: rangeEnd } : undefined;
  }, [series, embedded, zoom, truncated, rangeEnd, options.staleAfterSeconds]);
  const hasAuthoritativeRange = !embedded && !zoom && rangeStart !== undefined && rangeEnd !== undefined &&
    Number.isFinite(rangeStart) && Number.isFinite(rangeEnd) && rangeEnd > rangeStart;
  const timeStart = hasAuthoritativeRange && dataStart !== undefined ? Math.min(dataStart, rangeStart) : dataStart;
  const timeEnd = hasAuthoritativeRange && dataEnd !== undefined
    ? Math.max(dataEnd, rangeEnd)
    : staleTail && dataEnd !== undefined
      ? Math.max(dataEnd, staleTail.to)
      : dataEnd;
  const leadingGap = useMemo(() => {
    if (!hasAuthoritativeRange || truncated || dataStart === undefined || rangeStart === undefined || rangeStart >= dataStart) return undefined;
    const cadence = series.reduce<number | null>((known, entry) => {
      const own = sampleCadence(entry.points);
      return own === null ? known : Math.max(known ?? 0, own);
    }, null);
    if (cadence !== null && dataStart - rangeStart <= 1.5 * cadence) return undefined;
    return { from: rangeStart, to: dataStart };
  }, [hasAuthoritativeRange, truncated, dataStart, rangeStart, series]);
  const timeSpan = timeStart !== undefined && timeEnd !== undefined ? timeEnd - timeStart : 0;
  const timeDomain = useMemo(
    () => (timeStart !== undefined && timeEnd !== undefined ? plotTimeDomain(timeStart, timeEnd) : undefined),
    [timeStart, timeEnd],
  );
  // Calendar ticks sit on the dashboard zone's own boundaries and are placed by true instant. They are the default; only
  // an authored "linear" axis spaces its ticks evenly instead.
  const calendarTickList = useMemo(() => options.timeAxis !== "linear" && timeDomain ? calendarTicks(timeDomain[0], timeDomain[1], ticks.x, timeZone) : undefined, [options.timeAxis, timeDomain, ticks.x, timeZone]);
  const calendarLabels = useMemo(() => new Map((calendarTickList ?? []).map(tick => [tick.value, calendarTickLabel(tick, timeZone)] as const)), [calendarTickList, timeZone]);
  // The axis labels follow the domain the chart draws: the resolved one, or the nice extent of the plotted values.
  const plottedValues = useMemo(() => [...data, ...previousData].flatMap(entry => entry.points.flatMap(point => typeof point.value === "number" ? [point.value] : [])), [data, previousData]);
  // The chart draws exactly this domain, so its ticks and labels cannot diverge (flat series included).
  const axisDomain = useMemo<[number, number]>(() => domain ?? autoAxisDomain(plottedValues, yCount, options.display === "area"), [domain, plottedValues, yCount, options.display]);
  const yAxis = useMemo(() => chartYAxisLayout(plottedValues, widget.unit, options.decimals, options.yAxisLabel, options.axisUnit, axisDomain, yCount), [plottedValues, widget.unit, options.decimals, options.yAxisLabel, options.axisUnit, axisDomain, yCount]);
  const { left: axisLeft, separateUnit, scale: yScale } = yAxis;
  // The chart draws the domain the labels were computed for, and gridlines at exactly the labelled ticks.
  const plotDomain = yScale.domain;
  // Plot insets: the TanStack margins and every overlay (cursor, bands, events, brush) map time through these bounds.
  const { left: plotLeft, right: plotRight, plotWidth } = horizontalPlotBounds(width, !showAxis ? 6 : options.plotInsetLeft ?? axisLeft, !showAxis ? 6 : options.plotInsetRight ?? 8);
  useEffect(() => {
    eventSpanRef.current = { timeSpan, plotWidth };
  }, [timeSpan, plotWidth]);
  const xAt = useCallback(
    (time: number) => (timeDomain ? temporalPosition(time, timeDomain[0], timeDomain[1], plotLeft, plotLeft + plotWidth) : 0),
    [timeDomain, plotLeft, plotWidth],
  );
  const bandBox = (from: number, to: number) => ({ left: xAt(from), width: Math.max(1.5, xAt(to) - xAt(from)) });
  const cursorX = cursor && !embedded && timeDomain && timeSpan > 0 && cursor.timestamp >= timeDomain[0] && cursor.timestamp <= timeDomain[1]
    ? xAt(cursor.timestamp) : undefined;
  const eventStart = timeStart ?? 0, eventEnd = timeEnd ?? 0;
  const eventsInView = useMemo(
    () =>
      eventData.events.length > 0 && !embedded && timeStart !== undefined
        ? eventData.events.filter((event) => {
            const at = Date.parse(event.timestamp);
            return at <= eventEnd && Date.parse(event.endTimestamp ?? event.timestamp) >= eventStart;
          })
        : [],
    [eventData.events, embedded, timeStart, eventStart, eventEnd],
  );
  const visibleEvents = useMemo(() => eventsInView.slice(0, 20), [eventsInView]);
  const eventHandles = useMemo(
    () =>
      layoutEventHandles(visibleEvents, {
        eventStart,
        eventEnd,
        plotLeft,
        plotWidth,
        chartWidth: width,
        xAt,
      }),
    [visibleEvents, eventStart, eventEnd, plotLeft, plotWidth, width, xAt],
  );
  const [hoveredEventKey, setHoveredEventKey] = useState<string | null>(null);
  const [pinnedEventKey, setPinnedEventKey] = useState<string | null>(null);
  const [nearbyEventKey, setNearbyEventKey] = useState<string | null>(null);
  const closeEventTimerRef = useRef<number | null>(null);
  const clearCloseEventTimer = useCallback(() => {
    if (closeEventTimerRef.current !== null) {
      window.clearTimeout(closeEventTimerRef.current);
      closeEventTimerRef.current = null;
    }
  }, []);
  const scheduleCloseHoveredEvent = useCallback(() => {
    clearCloseEventTimer();
    closeEventTimerRef.current = window.setTimeout(() => {
      setHoveredEventKey(null);
      closeEventTimerRef.current = null;
    }, 170);
  }, [clearCloseEventTimer]);
  useEffect(() => () => clearCloseEventTimer(), [clearCloseEventTimer]);
  useEffect(() => {
    if (!pinnedEventKey) return;
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") setPinnedEventKey(null);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [pinnedEventKey]);
  const activeEventKey = pinnedEventKey ?? hoveredEventKey;
  const activeEventHandle = useMemo(
    () => (activeEventKey ? eventHandles.find((h) => h.key === activeEventKey) ?? null : null),
    [activeEventKey, eventHandles],
  );
  // With an axis, a tick on the plot's top edge centres its 10.5 px label (a 13 px line box) there, so the inset holds
  // half of it; a shorter inset cuts the label at the plot frame.
  const eventTop = !showAxis ? 6 : Math.max(separateUnit ? 14 : 7, eventHandles.length > 0 ? 13 : 0);
  const eventBottom = !showAxis ? 6 : options.xAxisLabel ? 36 : 21;
  // Drag across the plot to select a time window. The pointer maps onto the displayed domain, so a drag selects what the plot shows.
  const brush = useTimeWindowBrush({
    enabled: !embedded && !!extent,
    revision: series,
    window: zoom ?? extent ?? NO_WINDOW,
    point: (clientX: number, clientY: number): BrushPoint | null => {
      const box = ref.current?.getBoundingClientRect();
      if (!box?.width || !box.height || !timeDomain) return null;
      const rawX = (clientX - box.left) * width / box.width, y = (clientY - box.top) * height / box.height;
      const x = Math.max(plotLeft, Math.min(plotLeft + plotWidth, rawX));
      return { x, y, inPlot: rawX >= plotLeft && rawX <= plotLeft + plotWidth && y >= eventTop && y <= height - eventBottom, timestamp: timeDomain[0] + (x - plotLeft) / Math.max(1, plotWidth) * (timeDomain[1] - timeDomain[0]) };
    },
    commit: (candidate) => {
      if (!extent) return false;
      // Where the dashboard can take a range, a drag sets the whole dashboard's window and this chart keeps no local zoom.
      // Its span is the dashboard's own minimum, not the refinement's, because the dashboard re-queries at its planned step.
      if (apply) {
        const dashboardRange = normalizeTimeWindow(candidate, extent, dashboardMinimumSpan);
        if (!dashboardRange) return false;
        setSelection(undefined);
        apply(dashboardRange);
        return true;
      }
      const accepted = normalizeTimeWindow(candidate, extent, minimumSpan);
      if (!accepted) return false;
      if (zoom && sameTimeWindow(accepted, zoom)) return false;
      setSelection({ source: series, window: accepted });
      return true;
    },
    onStart: () => {},
  });
  // No-sample bands: time that no series in the result observes. A truncated result may simply lack samples, so it
  // draws no bands and no tail. The stale tail owns everything after the latest observation.
  const bands = useMemo(() => {
    if (embedded || truncated || dataStart === undefined || dataEnd === undefined || dataEnd <= dataStart) return [];
    const holes = uncoveredIntervals(coverage, [dataStart, dataEnd]);
    return staleTail
      ? holes.flatMap((hole) => hole.from >= staleTail.from ? [] : [{ from: hole.from, to: Math.min(hole.to, staleTail.from) }])
      : holes;
  }, [coverage, embedded, truncated, dataStart, dataEnd, staleTail]);
  const visibleBands = embedded || emptyZoom ? [] : bands;
  // Breaches are a function of the visible samples and the thresholds alone. Cursor moves and resizes never recompute them,
  // and each series keeps its own step (null when unknown).
  const breaches = useMemo<SeriesBreachInterval[]>(
    () => embedded ? [] : timeSeriesBreaches(visibleSeries.slice(0, MAX_SERIES).map(entry => ({ points: entry.points, step: sampleCadence(entry.points) })), options.thresholds),
    [embedded, visibleSeries, options.thresholds],
  );
  // Intervals are clipped to the plotted window, so the footer never counts time the plot does not show.
  const windowBreaches = useMemo(() => timeDomain ? clampBreaches(breaches, timeDomain) : breaches, [breaches, timeDomain]);
  const breachLevels = useMemo(() => breachSummary(windowBreaches), [windowBreaches]);
  // A widget with a warning or critical status always reserves its breach line, so the plot's height is a function of the
  // configuration alone. Whether a breach is active only changes the words on that line, never the layout.
  // A restored reading shows no breach words until a live result settles: its breaches are not the current window's.
  const restored = useWidgetAttentionContext()?.restored === true;
  const reservesBreachLine = !embedded && (options.thresholds ?? []).some(threshold => threshold.status === "warning" || threshold.status === "critical");
  // Bands: one per merged span with time in it, so instants (single samples) get no zero-width band. Spans closer than one
  // pixel merge into one band. Each level keeps its most recent bands, and warning is drawn before critical so that critical
  // paints over any overlap.
  const bandPlan = useMemo(() => {
    const msPerPixel = timeDomain && plotWidth > 0 ? (timeDomain[1] - timeDomain[0]) / plotWidth : 0;
    return breachBands(windowBreaches, msPerPixel, BREACH_BAND_LIMIT);
  }, [windowBreaches, timeDomain, plotWidth]);
  // The stroke is derived from each series' plotted points, so it sits on the drawn line. Threshold crossings are
  // interpolated, which makes entry and exit symmetric. Nothing here depends on the cursor.
  const breachEmphasis = useMemo(() => embedded ? [] : data.map((entry, index) => breachEmphasisPoints(entry.plotPoints, options.thresholds).map(point => ({ ...point, seriesIndex: index }))), [embedded, data, options.thresholds]);
  const intervalCount = visibleBands.length + (staleTail ? 1 : 0);
  const gapsHidden = !embedded && !!truncated && dataStart !== undefined;
  const tailBox = staleTail ? bandBox(staleTail.from, staleTail.to) : undefined;
  // The tail says when its samples stopped if it can hold that, and otherwise says "No samples". It is unlabelled only
  // when neither fits.
  const tailLabel = staleTail && tailBox
    ? fittingBandLabel([`No samples since ${formatTimeTick(staleTail.from, 0, timeZone)}`, "No samples"], tailBox.width, measureLabel)
    : undefined;

  // The band behind the first three series: one area per contiguous stretch, lighter than the line it surrounds. The band never
  // widens the y domain, which is fixed above, so it is clipped rather than rescaling the chart.
  const bandAreas = useMemo(() => baselines.slice(0, BASELINE_BANDS).flatMap(entry => data[entry.index] ? bandSegments(entry.points, baseline?.stepMs ?? 0).map((points, part) => ({ id: `baseline-${entry.index}-${part}`, series: entry.index, points, fill: data[entry.index].color })) : []), [baselines, data, baseline?.stepMs]);
  const definition = useMemo(
    () =>
      defineChart({
        marks: [
          ...bandAreas.map(area => decorative(areaY(area.points, { id: area.id, x: "timestamp", y1: "lower", y2: "upper", fill: area.fill, fillOpacity: .12 }))),
          ...previousData.map((entry, index) => decorative(lineY(entry.plotPoints, { id: `previous-${index}`, x: "timestamp", y: "value", stroke: entry.color, strokeWidth: options.lineWidth ?? 1.8, strokeDasharray: "5 4", strokeOpacity: .7, curve: CURVES[options.curve ?? "linear"] }))),
          ...data.flatMap((entry, index) => [
          // Fills paint behind observations, one per observed run with the zero-anchored gradient of its own range. Only the line owns hit testing.
          ...(areaFills.fills.filter(fill => fill.series === index).map(fill => decorative(areaY(fill.points, {
            id: fill.id,
            x: "timestamp",
            y: "value",
            fill: `url(#${fill.gradientId})`,
            fillOpacity: 1,
            curve: CURVES[options.curve ?? "linear"],
          })))),
          lineY(entry.plotPoints, {
            id: `line-${index}`,
            x: "timestamp",
            y: "value",
            // Shared timestamps still need distinct groups for nearest-line focus.
            z: "seriesIndex",
            stroke: entry.color,
            strokeWidth: options.lineWidth ?? 1.8,
            curve: CURVES[options.curve ?? "linear"],
            points: options.showPoints ? true : undefined,
          }),
          // An isolated observation has no segment, so it gets its own dot. The dots are decorative: they never take focus
          // or hover, so each observation is still visited once, on the line.
          ...(!options.showPoints && entry.dotPoints.some((point) => point.value !== null) ? [decorative(lineY(entry.dotPoints, {
            id: `isolated-${index}`,
            x: "timestamp",
            y: "value",
            stroke: entry.color,
            strokeWidth: 0,
            points: true,
          }))] : []),
          ]),
          // The breaching stretch of each series, drawn heavier over its line. Decorative, so the line keeps focus and hover.
          ...breachEmphasis.flatMap((points, index) => points.length && data[index] ? [decorative(lineY(points, {
            id: `breach-${index}`,
            x: "timestamp",
            y: "value",
            // Grouped by series, like the line it sits on, so the marks keep a stable identity across updates.
            z: "seriesIndex",
            stroke: data[index].color,
            strokeWidth: (options.lineWidth ?? 1.8) + 1.5,
            curve: CURVES[options.curve ?? "linear"],
          }))] : []),
          // The focus guide: a dashed rule at the focused x. It reads focus state only, so it adds no scale input.
          ...(embedded ? [] : [crosshair({ x: { stroke: "var(--gamma-chart-axis, var(--gamma-muted, #52636f))", strokeOpacity: .7, strokeWidth: 1, strokeDasharray: "3 3" }, y: false })]),
        ],
        scales: {
          x: {
            scale: timeDomain ? scaleLinear().domain(timeDomain) : scaleLinear,
            // Vertical gridlines at the x ticks. Off by default, and showGrid false turns off every gridline.
            grid: options.gridX && options.showGrid !== false
              ? { stroke: GRIDLINE_STROKE, strokeOpacity: 1, strokeDasharray: gridDashArray(options.gridStyle) }
              : undefined,
            axis: !showAxis
              ? false
              : {
                  label: options.xAxisLabel
                    ? { text: options.xAxisLabel, opacity: 1 }
                    : undefined,
                  line: false,
                  ticks: calendarTickList
                    ? { values: calendarTickList.map(tick => tick.value), line: false, padding: 6, format: (value: number) => calendarLabels.get(value) ?? "—" }
                    : { count: ticks.x, line: false, padding: 6, format: (value: number) => formatTimeTick(value, timeSpan, timeZone) },
                  tickLabels: {
                    opacity: 1,
                    fontSize: 10.5,
                    thin: { minGap: 10, priority: "ends" },
                  },
                },
          },
          y: {
            scale: scaleLinear().domain(plotDomain),
            nice: false,
            grid:
              options.showGrid === false
                ? false
                : {
                    // The grid token is already the quiet colour the line should have. The chart library's default
                    // opacity (0.11) on top of it left the lines invisible, so the opacity is stated.
                    stroke: "var(--gamma-chart-grid, var(--gamma-border, #e4ebed))",
                    strokeOpacity: 1,
                    strokeDasharray: gridDashArray(options.gridStyle),
                  },
            axis: !showAxis
              ? false
              : {
                  label: options.yAxisLabel
                    ? { text: options.yAxisLabel, opacity: 1 }
                    : undefined,
                  line: false,
                  ticks: {
                    values: yScale.ticks,
                    line: false,
                    format: (value: number) => yScale.label(value, !separateUnit),
                  },
                  tickLabels: {
                    opacity: 1,
                    fontSize: 10.5,
                    thin: { minGap: 10, priority: "ends" },
                  },
                },
          },
        },
        margin: { top: eventTop, right: plotRight, bottom: eventBottom, left: plotLeft },
        clip: true,
        // The zero-anchored gradients, one per distinct run, drawn only when the chart is an area.
        gradients: areaFills.fills.length > 0 ? areaFills.gradients : undefined,
        // The primary-point ring: a 4px disc in the surface colour with a 2px stroke in the series colour. No glow or blur.
        theme: { ...configuredTheme(options), focusRing: { radius: 4, strokeWidth: 2, fill: "var(--widget-background, var(--gamma-bg))" } },
        // Built-in strategy identity preserves TanStack's segment hit testing.
        focus: embedded
          ? false
          : tooltipEnabled
            ? focusNearestX
            : focusGroupX,
        svgAnimation: false,
        tooltip:
          options.showTooltip === false
            ? false
            : tooltipEnabled
              ? { use: plotTooltip.extension, sticky: true }
              : {
                  use: tooltip,
                  portal: themedPortal,
                  sticky: true,
                  className: styles.tooltip,
                  format: (point) =>
                    `${point.datum.series}\n${detailTimeFormat.format(new Date(point.datum.timestamp))}\n${typeof point.datum.value === "number" ? formatMetricDetails(point.datum.value, widget.unit, options.decimals) : NO_DATA}`,
                },
      }),
    [
      bandAreas,
      data,
      previousData,
      widget.unit,
      separateUnit,
      yScale,
      plotDomain,
      options,
      ticks.x,
      timeSpan,
      timeDomain,
      showAxis,
      embedded,
      tooltipEnabled,
      plotTooltip.extension,
      plotLeft,
      plotRight,
      eventTop,
      eventBottom,
      areaFills,
      breachEmphasis,
      calendarTickList,
      calendarLabels,
      timeZone,
      detailTimeFormat,
    ],
  );

  const activeEventPopover = !embedded && tooltipEnabled && activeEventHandle
    ? {
        ev: activeEventHandle.event,
        severity: activeEventHandle.event.severity ?? "unclassified",
        duration: formatEventDuration(activeEventHandle.event.timestamp, activeEventHandle.event.endTimestamp),
        isPinned: pinnedEventKey === activeEventHandle.key,
        popoverWidth: Math.min(276, Math.max(210, width - 16)),
        anchorX: activeEventHandle.centerPx,
        anchorY: eventTop + (activeEventHandle.showFlag ? 27 : activeEventHandle.railRow === 1 ? 26 : 16),
        nearbyHandles: activeEventHandle.nearbyIndices
          .map((idx) => eventHandles[idx])
          .filter((item): item is NonNullable<typeof item> => !!item)
          .slice(0, 4),
        categoryLabel:
          activeEventHandle.event.category === "deployment"
            ? "Deploy"
            : activeEventHandle.event.category === "release"
              ? "Release"
              : activeEventHandle.event.category === "incident"
                ? "Incident"
                : activeEventHandle.event.category === "alert"
                  ? "Alert"
                  : activeEventHandle.event.category === "maintenance"
                    ? "Maint"
                    : activeEventHandle.event.category === "annotation"
                      ? "Note"
                      : "Event",
      }
    : null;

  return (
    <div className={`${styles.chart}${refinedFor?.state === "pending" ? ` ${styles.refreshHost}` : ""}`} aria-busy={refinedFor?.state === "pending" || undefined} data-series-count={data.length} data-plotted-samples={data.reduce((count, entry) => count + entry.points.length, 0)} data-chart-window-start={zoom?.start} data-chart-window-end={zoom?.end} data-time-domain-start={timeDomain?.[0]} data-time-domain-end={timeDomain?.[1]} data-prior-overlay={previousData.length || undefined}>
      {/* The crop stays on screen while the finer samples load, so the cue says a finer line is on its way. */}
      {refinedFor?.state === "pending" && <span className={styles.refreshNotice}>Loading finer samples…</span>}
      <div
        className={`${styles.plot} ${chartEntrance.tanstackPlot} ${chartStyles.brushablePlot}`}
        ref={ref}
        {...brush.handlers}
        data-chart-entering={entering || undefined}
        data-chart-updating={updating}
        data-brush-active={brush.active || undefined}
        style={{ touchAction: "pan-y", userSelect: "none", cursor: !embedded && !emptyZoom ? "crosshair" : undefined }}
        onPointerMoveCapture={(event) => {
          brush.handlers.onPointerMoveCapture(event);
          const target = event.target as HTMLElement | null;
          const onEventTarget =
            !!target?.closest('[data-event-handle="true"]') ||
            !!target?.closest('[data-event-tooltip="true"]');
          if (!embedded && tooltipEnabled && !brush.active && eventHandles.length > 0 && ref.current) {
            if (target?.closest('[data-event-tooltip="true"]')) {
              clearCloseEventTimer();
              plotTooltip.dismissHover();
              return;
            }
            const box = ref.current.getBoundingClientRect();
            if (box.width > 0 && box.height > 0) {
              const localX = ((event.clientX - box.left) * width) / box.width;
              const localY = ((event.clientY - box.top) * height) / box.height;
              const nearest = findNearestEventHandle(localX, eventHandles, 15);
              setNearbyEventKey(nearest?.key ?? null);
              const inHandleRail = localY >= Math.max(0, eventTop - 12) && localY <= eventTop + 32;
              if (nearest && (inHandleRail || onEventTarget)) {
                if (!pinnedEventKey) {
                  clearCloseEventTimer();
                  setHoveredEventKey(nearest.key);
                }
                plotTooltip.dismissHover();
                return;
              }
              if (!onEventTarget && hoveredEventKey && !pinnedEventKey) {
                scheduleCloseHoveredEvent();
              }
            }
          }
          if (onEventTarget) {
            plotTooltip.dismissHover();
            return;
          }
          if (tooltipEnabled && !brush.active) plotTooltip.onInteract();
        }}
        onPointerLeave={() => {
          setNearbyEventKey(null);
          if (!pinnedEventKey) scheduleCloseHoveredEvent();
        }}
        onPointerDownCapture={(event) => {
          const target = event.target as HTMLElement | null;
          if (target?.closest('[data-event-handle="true"]') || target?.closest('[data-event-tooltip="true"]')) return;
          if (pinnedEventKey) setPinnedEventKey(null);
          brush.handlers.onPointerDownCapture(event);
          if (tooltipEnabled) plotTooltip.onInteract();
        }}
        onKeyDownCapture={tooltipEnabled ? plotTooltip.onInteract : undefined}
        onFocusCapture={tooltipEnabled ? plotTooltip.onFocus : undefined}
        onBlurCapture={tooltipEnabled ? plotTooltip.onBlur : undefined}
      >
        {showAxis && separateUnit && <span className={styles.axisUnit} title={yScale.unit} data-chart-axis-unit>{yScale.unit}</span>}
        {!embedded && !emptyZoom && (zoom ? (
          <button
            type="button"
            className={chartStyles.resetZoomChip}
            onClick={(e) => { e.stopPropagation(); setSelection(undefined); }}
            title="Return to full time range"
          >
            Reset zoom
          </button>
        ) : (
          <span className={chartStyles.zoomHint} aria-hidden="true">Drag to zoom</span>
        ))}
        {/* Breach bands come before the no-sample hatches, so a hatch paints over any band it touches. */}
        {!embedded && !emptyZoom && timeDomain && bandPlan.spans.length > 0 && <BreachBands spans={bandPlan.spans} timeDomain={timeDomain} left={plotLeft} width={plotWidth} top={eventTop} bottom={eventBottom} />}
        {leadingGap && (() => {
          const box = bandBox(leadingGap.from, leadingGap.to);
          const label = fittingBandLabel(["No samples"], box.width, measureLabel);
          return (
            <span role="img" aria-label={`No samples before ${timestampFormat.format(new Date(leadingGap.to))}`} className={`${hatchStyles.hatch} ${styles.noSampleBand}`} data-leading-gap data-from={leadingGap.from} data-to={leadingGap.to} style={{ ...box, top: eventTop, bottom: eventBottom }}>
              {label && <span aria-hidden="true" className={styles.noSampleLabel}>{label}</span>}
            </span>
          );
        })()}
        {visibleBands.map((band) => {
          const box = bandBox(band.from, band.to);
          // A label is drawn only when its band can hold it, so it is never clipped. The aria-label keeps the times.
          const label = fittingBandLabel(["No samples"], box.width, measureLabel);
          return (
            <span key={`${band.from}-${band.to}`} role="img" aria-label={`No samples from ${timestampFormat.format(new Date(band.from))} to ${timestampFormat.format(new Date(band.to))}`} className={`${hatchStyles.hatch} ${styles.noSampleBand}`} data-no-sample-band data-from={band.from} data-to={band.to} style={{ ...box, top: eventTop, bottom: eventBottom }}>
              {label && <span aria-hidden="true" className={styles.noSampleLabel}>{label}</span>}
            </span>
          );
        })}
        {staleTail && tailBox && <span role="img" aria-label={`No samples after ${timestampFormat.format(new Date(staleTail.from))}`} className={`${hatchStyles.hatch} ${styles.noSampleBand}`} data-stale-tail data-from={staleTail.from} data-to={staleTail.to} style={{ ...tailBox, top: eventTop, bottom: eventBottom }}>
          {tailLabel && <span aria-hidden="true" className={styles.noSampleLabel}>{tailLabel}</span>}
        </span>}
        {emptyZoom ? <div className={styles.state} role="status">No recorded observations in this window. Reset chart zoom to return to the full view.</div> : <Chart
          definition={definition}
          height={height}
          width={width}
          style={{ width: "100%", maxWidth: "100%" }}
          ariaLabel={widget.title}
          tabIndex={embedded ? -1 : undefined}
          onRender={embedded ? associateDescription : plotTooltip.onRender}
          onFocusChange={tooltipEnabled ? plotTooltip.onFocusChange : undefined}
          onSelect={tooltipEnabled ? plotTooltip.onSelect : undefined}
          ariaDescription={`${data.length} time series.${embedded ? "" : ` Use arrow keys to explore individual values. ${apply ? "Drag horizontally to set the dashboard time range" : "Drag horizontally to select a time window"}, or use Compare window.`}`}
        />}
        <TimeBrushOverlay preview={brush.preview} top={eventTop} bottom={eventBottom} />
        {/* One marker per drawn band, for assistive tools and tests. The band itself is the chart's decorative area. */}
        {bandAreas.map(area => <span key={area.id} hidden data-baseline-band data-series={area.series} data-from={area.points[0].timestamp} data-to={area.points[area.points.length - 1].timestamp} />)}
        {/* Runs of samples outside the band are a dotted rule under the plot, in the series colour. */}
        {baselineOn && baselines.flatMap(entry => data[entry.index] ? entry.runs.map((run, part) => <span key={`run-${entry.index}-${part}`} aria-hidden="true" data-baseline-run data-series={entry.index} data-from={run.start} data-to={run.end} style={{ position: "absolute", left: xAt(run.start), width: Math.max(1.5, xAt(run.end) - xAt(run.start)), bottom: eventBottom, borderBottom: `2px dotted ${data[entry.index].color}`, height: 0, pointerEvents: "none" }} />) : [])}
        {cursorX !== undefined && <span aria-hidden="true" className={styles.sharedCursor}
          data-chart-cursor-time={cursor!.timestamp} data-chart-cursor-source={cursor!.source}
          style={{ left: cursorX, top: eventTop, bottom: eventBottom }} />}
        {!embedded && plotDomain[1] > plotDomain[0] && !emptyZoom && (options.thresholds ?? []).filter(threshold => threshold.value > plotDomain[0] && threshold.value <= plotDomain[1]).map((threshold, index) => {
          const top = eventTop + (plotDomain[1] - threshold.value) / (plotDomain[1] - plotDomain[0]) * Math.max(0, height - eventTop - eventBottom);
          // The label sits above its line at the left end, where the newest data on the right is never covered.
          // It moves below the line when there is less than 16px above it inside the plot.
          return <span key={`${threshold.value}-${index}`} role="img" aria-label={`${threshold.label ? `${threshold.label}: ` : "Threshold: "}${formatMetric(threshold.value, widget.unit, false, options.decimals)}`} className={styles.thresholdGuide} data-threshold-value={threshold.value} data-label-placement={top - eventTop < 16 ? "below" : "above"} style={{ left: plotLeft, right: plotRight, top, borderColor: thresholdPaint(threshold) }}><span aria-hidden="true">{threshold.label || formatMetric(threshold.value, widget.unit, false, options.decimals)}</span></span>;
        })}
        {!embedded && plotDomain[1] > plotDomain[0] && !emptyZoom && (options.referenceLines ?? []).filter(reference => reference.value >= plotDomain[0] && reference.value <= plotDomain[1]).map((reference, index) => {
          const top = eventTop + (plotDomain[1] - reference.value) / (plotDomain[1] - plotDomain[0]) * Math.max(0, height - eventTop - eventBottom);
          const alignRight = index % 2 === 1;
          return <span key={`reference-${index}`} role="img" aria-label={`${reference.label ?? "Reference"}: ${formatMetric(reference.value, widget.unit, false, options.decimals)}`} className={styles.thresholdGuide} data-reference-value={reference.value} data-label-placement={top - eventTop < 16 ? "below" : "above"} style={{ left: plotLeft, right: plotRight, top, borderColor: reference.color ?? "var(--gamma-warning)" }}><span aria-hidden="true" style={alignRight ? { left: "auto", right: 4, color: reference.color ?? undefined } : { color: reference.color ?? undefined }}>{reference.label ?? formatMetric(reference.value, widget.unit, false, options.decimals)}</span></span>;
        })}
        {!embedded && plotDomain[1] > plotDomain[0] && !emptyZoom && options.showZeroLine && plotDomain[0] <= 0 && plotDomain[1] >= 0 && <span aria-hidden="true" className={chartStyles.zeroLine} data-zero-line="" style={{ left: plotLeft, right: plotRight, top: eventTop + (plotDomain[1] / (plotDomain[1] - plotDomain[0])) * Math.max(0, height - eventTop - eventBottom) }} />}
        {eventEnd > eventStart && eventHandles.map((handle) => {
          const { event, isRange, leftPx, widthPx, railRow, showFlag, shortLabel } = handle;
          const isActive = activeEventHandle?.key === handle.key;
          const isNearby = nearbyEventKey === handle.key;
          const severity = event.severity ?? "unclassified";
          const openHandle = () => {
            clearCloseEventTimer();
            plotTooltip.dismissHover();
            setHoveredEventKey(handle.key);
          };
          const togglePin = (e: React.MouseEvent) => {
            e.stopPropagation();
            clearCloseEventTimer();
            plotTooltip.dismissHover();
            setPinnedEventKey((cur) => (cur === handle.key ? null : handle.key));
          };
          const handleLabel = `${event.category ? `${event.category}: ` : ""}${event.label} at ${detailTimeFormat.format(new Date(event.timestamp))}`;
          return (
            <span
              key={handle.key}
              aria-hidden={embedded || !tooltipEnabled ? "true" : undefined}
              data-annotation-timestamp={event.timestamp}
              data-annotation-interval={isRange ? "true" : undefined}
              data-severity={severity}
              data-event-category={event.category ?? undefined}
              data-active={isActive ? "true" : undefined}
              data-nearby={isNearby ? "true" : undefined}
              className={isRange ? styles.eventRange : styles.eventLine}
              style={{ left: leftPx, width: widthPx, top: eventTop, bottom: eventBottom }}
            >
              {!embedded && tooltipEnabled && (
                isRange ? (
                  <button
                    type="button"
                    className={styles.eventRangeHandle}
                    data-event-handle="true"
                    data-severity={severity}
                    data-active={isActive ? "true" : undefined}
                    data-nearby={isNearby ? "true" : undefined}
                    aria-label={handleLabel}
                    aria-expanded={isActive}
                    onPointerEnter={openHandle}
                    onPointerLeave={() => { if (!pinnedEventKey) scheduleCloseHoveredEvent(); }}
                    onFocus={openHandle}
                    onBlur={() => { if (!pinnedEventKey) scheduleCloseHoveredEvent(); }}
                    onPointerDownCapture={(e) => e.stopPropagation()}
                    onClick={togglePin}
                  />
                ) : (
                  <button
                    type="button"
                    className={styles.eventHandle}
                    data-event-handle="true"
                    data-rail-row={railRow}
                    data-severity={severity}
                    data-active={isActive ? "true" : undefined}
                    data-nearby={isNearby ? "true" : undefined}
                    aria-label={handleLabel}
                    aria-expanded={isActive}
                    onPointerEnter={openHandle}
                    onPointerLeave={() => { if (!pinnedEventKey) scheduleCloseHoveredEvent(); }}
                    onFocus={openHandle}
                    onBlur={() => { if (!pinnedEventKey) scheduleCloseHoveredEvent(); }}
                    onPointerDownCapture={(e) => e.stopPropagation()}
                    onClick={togglePin}
                  >
                    <span className={styles.eventHandleGem} aria-hidden="true" />
                  </button>
                )
              )}
              {showFlag && (
                <button
                  type="button"
                  className={styles.eventFlag}
                  data-event-handle="true"
                  data-severity={severity}
                  data-active={isActive ? "true" : undefined}
                  onPointerEnter={openHandle}
                  onPointerLeave={() => { if (!pinnedEventKey) scheduleCloseHoveredEvent(); }}
                  onPointerDownCapture={(e) => e.stopPropagation()}
                  onClick={togglePin}
                >
                  {shortLabel}
                </button>
              )}
            </span>
          );
        })}
        {activeEventPopover && (
          <EventTooltipHost
            anchorRef={ref}
            anchorX={activeEventPopover.anchorX}
            anchorY={activeEventPopover.anchorY}
            popoverWidth={activeEventPopover.popoverWidth}
          >
            <div
              role="dialog"
              aria-label={`Event details: ${activeEventPopover.ev.label}`}
              data-event-tooltip="true"
              data-severity={activeEventPopover.severity}
              className={styles.eventTooltip}
              style={{ width: activeEventPopover.popoverWidth }}
              onPointerEnter={() => {
                clearCloseEventTimer();
                plotTooltip.dismissHover();
              }}
              onPointerLeave={() => { if (!pinnedEventKey) scheduleCloseHoveredEvent(); }}
              onPointerDownCapture={(e) => e.stopPropagation()}
            >
              <div className={styles.eventTooltipHeader}>
                <span className={styles.eventTooltipBadges}>
                  <span className={styles.eventTooltipBadge} data-severity={activeEventPopover.severity}>
                    {activeEventPopover.categoryLabel}
                  </span>
                  {activeEventPopover.ev.service && <span className={styles.eventTooltipTag}>{activeEventPopover.ev.service}</span>}
                  {activeEventPopover.isPinned && <span className={styles.eventTooltipPin}>Pinned</span>}
                </span>
                {activeEventPopover.isPinned && (
                  <button
                    type="button"
                    className={styles.eventTooltipClose}
                    aria-label="Close event details"
                    onClick={() => {
                      setPinnedEventKey(null);
                      setHoveredEventKey(null);
                    }}
                  >
                    ×
                  </button>
                )}
              </div>
              <p className={styles.eventTooltipTitle}>{activeEventPopover.ev.label}</p>
              <div className={styles.eventTooltipMeta}>
                <time dateTime={activeEventPopover.ev.timestamp}>{detailTimeFormat.format(new Date(activeEventPopover.ev.timestamp))}</time>
                {activeEventPopover.ev.endTimestamp && (
                  <>
                    <span>→</span>
                    <time dateTime={activeEventPopover.ev.endTimestamp}>{detailTimeFormat.format(new Date(activeEventPopover.ev.endTimestamp))}</time>
                  </>
                )}
                {activeEventPopover.duration && <span>· {activeEventPopover.duration}</span>}
              </div>
              {activeEventPopover.ev.description && <p className={styles.eventTooltipDesc}>{activeEventPopover.ev.description}</p>}
              {activeEventPopover.ev.tags && activeEventPopover.ev.tags.length > 0 && (
                <div className={styles.eventTooltipTags}>
                  {activeEventPopover.ev.tags.slice(0, 5).map((tag) => (
                    <TagBadge key={tag} tag={tag} size="xs" />
                  ))}
                </div>
              )}
              <EventPopoverQuickLinks
                event={activeEventPopover.ev}
                timeZone={timeZone}
                onAction={() => {
                  setPinnedEventKey(null);
                  setHoveredEventKey(null);
                }}
              />
              {activeEventPopover.nearbyHandles.length > 0 && (
                <div className={styles.eventTooltipNearby}>
                  <span className={styles.eventTooltipNearbyLabel}>
                    Also nearby ({activeEventPopover.nearbyHandles.length})
                  </span>
                  <div className={styles.eventTooltipNearbyList}>
                    {activeEventPopover.nearbyHandles.map((sibling) => (
                      <button
                        key={sibling.key}
                        type="button"
                        className={styles.eventTooltipNearbyBtn}
                        onMouseEnter={() => {
                          if (!pinnedEventKey) setHoveredEventKey(sibling.key);
                        }}
                        onClick={(e) => {
                          e.stopPropagation();
                          setPinnedEventKey(sibling.key);
                          setHoveredEventKey(sibling.key);
                        }}
                      >
                        {sibling.shortLabel}
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </div>
          </EventTooltipHost>
        )}
      </div>
      {(options.showLegend !== false || !embedded) && <div className={styles.chartFooter} data-chart-footer data-timeseries-footer role="group" aria-label="Chart legend and controls" tabIndex={previousData.length > 0 ? 0 : undefined}>
      {emptyCurrent && previousData.length > 0 && <span role="status" className={styles.notice}>No current observations in this window; the dashed lines show the preceding period.</span>}
      {refineFailed && <span role="status" className={styles.notice}>Showing dashboard-resolution samples.</span>}
      {gapsHidden && <span className={styles.notice}>Gaps not shown: the provider result was truncated</span>}
      {intervalCount > 0 && <details className={styles.gapDetails} data-gap-intervals onKeyDown={(event) => {
        // Escape closes an open list and returns focus to its summary, so the keyboard user keeps their place.
        if (event.key !== "Escape" || !event.currentTarget.open) return;
        event.stopPropagation();
        event.currentTarget.open = false;
        event.currentTarget.querySelector("summary")?.focus();
      }}>
        <summary>No samples in {intervalCount} {intervalCount === 1 ? "interval" : "intervals"}</summary>
        {/* The open list floats above the footer (see charts.module.css), so opening it never changes the plot's height. */}
        <ul tabIndex={0} aria-label="No-sample intervals" data-gap-list>
          {visibleBands.map((band) => <li key={`${band.from}-${band.to}`}>{detailTimeFormat.format(new Date(band.from))}–{detailTimeFormat.format(new Date(band.to))}</li>)}
          {staleTail && <li>{detailTimeFormat.format(new Date(staleTail.from))}–{detailTimeFormat.format(new Date(staleTail.to))}, after the latest sample</li>}
        </ul>
      </details>}
      {staleTail && <span className={styles.notice}>Latest sample {detailTimeFormat.format(new Date(staleTail.from))}, before the end of the range.</span>}
      {baselineOn && baseline && <span className={styles.notice} data-baseline-chip>{`Band: ${baseline.window === "rolling" ? "12 samples before the last 6" : comparisonLabel(baseline.window, baseline.span)}`}</span>}
      {baselineOn && baseline?.state === "unavailable" && <span role="status" className={styles.notice}>Baseline unavailable: no earlier period for this range</span>}
      {baselineOn && baseline?.state === "error" && <span role="status" className={styles.notice}>Baseline unavailable: the earlier period did not load</span>}
      {baselineOn && baseline?.partial && <span className={styles.notice}>Partial earlier result</span>}
      {baselineOn && outsideBaseline.length === 1 && <span className={styles.notice} data-baseline-runs={outsideBaseline[0].index}>{`Outside the ${baselineLabel} range${data.length > 1 ? ` for ${data[outsideBaseline[0].index].name}` : ""} ${baselineRunsText(outsideBaseline[0].runs, at => runClock.format(new Date(at)))}`}</span>}
      {/* Several series outside their band would be a paragraph per series; they fold into one line that opens a list. */}
      {baselineOn && outsideBaseline.length > 1 && <details className={styles.gapDetails} data-baseline-outside onKeyDown={(event) => {
        if (event.key !== "Escape" || !event.currentTarget.open) return;
        event.stopPropagation();
        event.currentTarget.open = false;
        event.currentTarget.querySelector("summary")?.focus();
      }}>
        <summary>Outside the {baselineLabel} range in {outsideBaseline.length} series</summary>
        <ul tabIndex={0} aria-label={`Outside the ${baselineLabel} range`} data-gap-list>
          {outsideBaseline.map(entry => <li key={`runs-${entry.index}`} data-baseline-runs={entry.index}>{`${data[entry.index].name}: ${baselineRunsText(entry.runs, at => runClock.format(new Date(at)))}`}</li>)}
        </ul>
      </details>}
      {reservesBreachLine && <BreachSummary summary={breachLevels} partial={!!truncated} unshaded={bandPlan.unshaded} pending={restored} />}
      {options.showLegend !== false && (
        <div className={styles.legend} role="list" aria-label="Latest values by series" data-series-count={data.length} tabIndex={data.length > 1 && !legendActivates ? 0 : undefined}>
          {data.map((entry, index) => {
            // Deliberately not hidden for one series: DESIGN.md keeps identity footer rows, and this footer
            // carries the latest reading and its aria labels. A lone generic series shows only its swatch and
            // reading; the widget title is its accessible name, and the full identity stays in the title.
            const titled = identityTitle !== undefined;
            const reading = entry.latest
              ? `${formatMetricDetails(entry.latest.value, widget.unit, options.decimals)} at ${new Date(entry.latest.timestamp).toISOString()}`
              : undefined;
            const itemLabel = titled ? (reading ? `${identityTitle}, latest valid sample: ${reading}` : `${identityTitle}: no valid sample`) : undefined;
            const reason = legendActivates ? legendReasons[index] : undefined;
            const content = (
              <>
                <span
                  className={styles.swatch}
                  aria-hidden="true"
                  style={{ background: entry.color }}
                />
                  {!titled && <span className={styles.legendName}>{displayLabels[index] === entry.name ? entry.name : <><span aria-hidden="true">{displayLabels[index]}</span><span className={styles.srOnly}>{entry.name}</span></>}</span>}
                  {options.legendStats && entry.stats && (
                    <span className={styles.legendStats} aria-hidden="true">
                      <span className={styles.legendStat}><em>avg</em> {formatMetric(entry.stats.avg, "", true, options.decimals)}</span>
                      <span className={styles.legendStat}><em>max</em> {formatMetric(entry.stats.max, "", true, options.decimals)}</span>
                    </span>
                  )}
                  <span
                    className={styles.legendValue}
                    title={options.showTooltip === false ? undefined : entry.latest
                      ? `Latest valid sample · ${timestampFormat.format(new Date(entry.latest.timestamp))}`
                      : "No valid sample"}
                    aria-label={titled ? undefined : entry.latest
                      ? `${entry.name}, latest valid sample: ${formatMetricDetails(entry.latest.value, widget.unit, options.decimals)} at ${new Date(entry.latest.timestamp).toISOString()}`
                      : `${entry.name}: no valid sample`}
                    data-legend-value={entry.latest?.value}
                    data-legend-timestamp={entry.latest?.timestamp}
                  >
                    {entry.latest
                      ? formatMetric(entry.latest.value, widget.unit, false, options.decimals)
                      : "—"}
                  </span>
              </>
            );
            if (legendActivates) {
              // The entry is a button, so the keyboard and touch activate it the same way. A missing label keeps it
              // focusable with aria-disabled and its reason, rather than hiding the series.
              return (
                <span className={`${styles.legendItem} ${styles.legendAction}`} role="listitem" key={`${entry.name}-${index}`}>
                  <button
                    type="button"
                    ref={legendRoving.ref(index)}
                    className={styles.legendButton}
                    tabIndex={index === legendRoving.tabStop ? 0 : -1}
                    aria-label={itemLabel}
                    aria-disabled={reason ? "true" : undefined}
                    aria-describedby={reason ? `${legendId}-${index}` : undefined}
                    title={reason ?? `Filter: ${entry.name}`}
                    data-legend-series={entry.name}
                    data-filter-active={isApplied(legendContexts[index]) ? "" : undefined}
                    aria-current={isApplied(legendContexts[index]) ? "true" : undefined}
                    onFocus={legendRoving.onFocus(index)}
                    onClick={() => { if (!reason) onActivate?.(legendContexts[index]); }}
                    onKeyDown={legendRoving.onKeyDown(index)}
                  >
                    {content}
                  </button>
                  {reason && <span id={`${legendId}-${index}`} hidden>{reason}</span>}
                </span>
              );
            }
            return (
              <span
                className={styles.legendItem}
                role="listitem"
                key={`${entry.name}-${index}`}
                title={options.showTooltip === false ? undefined : titled ? `${identityTitle} · ${entry.name}` : entry.name}
                aria-label={itemLabel}
              >
                {content}
              </span>
            );
          })}
        </div>
      )}
      {previousData.length > 0 && zoom && <div className={styles.priorLegend} role="group" aria-label="Previous period overlay" tabIndex={0}>
        <span>Previous period · dashed · aligned to selected window</span>
        {previousData.map(entry => { const last = latestPoint(entry.original); const first = entry.original.points[0]; return <span key={entry.index} data-prior-series={entry.index} data-prior-original-first={first?.timestamp} data-prior-aligned-first={entry.points[0]?.timestamp} title={last ? `Previous sample: ${formatMetricDetails(last.value, widget.unit, options.decimals)} at ${new Date(last.timestamp).toISOString()}` : "No prior sample"}>
          <i aria-hidden="true" style={{ borderColor: entry.color }} />{previousIdentityTitle ?? seriesName(entry.original, entry.index)} · latest valid: {last ? <>{formatMetric(last.value, widget.unit, false, options.decimals)} <time dateTime={new Date(last.timestamp).toISOString()}>{timestampFormat.format(new Date(last.timestamp))}</time></> : NO_DATA}
        </span> })}
        {selection?.previous?.truncated && <span>Partial prior result</span>}
      </div>}
      {!embedded && (
        <WidgetFooterActions
          widget={widget}
          events={visibleEvents}
          compare={<TimeWindowLens title={widget.title} series={series} unit={widget.unit} decimals={options.decimals} zoom={zoom} onZoom={window => setSelection({ source: series, window })} onOverlay={(window, previous) => setSelection({ source: series, window, previous })} onReset={() => setSelection(undefined)} />}
          inspectPrior={previousData.map(entry => entry.original)}
          inspect={visibleSeries}
          inspectOpen={exactDataTimestamp !== null ? true : undefined}
          onInspectClose={() => setExactDataTimestamp(null)}
          inspectHighlightTimestamp={exactDataTimestamp ?? undefined}
        />
      )}
      </div>}

      {widget.annotationSource && !embedded && eventData.error && <p role="status">Events unavailable: {eventData.error}</p>}
      {widget.annotationSource && !embedded && !!eventData.omitted && <p>{eventData.omitted} invalid or excess event records omitted.</p>}
      {widget.annotationSource && !embedded && eventsInView.length > visibleEvents.length && <p>{eventsInView.length - visibleEvents.length} additional events in view omitted.</p>}
      {widget.annotationSource && !embedded && eventData.truncated && <p>Event source response is partial.</p>}
      {plotTooltip.panel}
      {series.length > MAX_SERIES && (
        <span className={styles.notice} role="status">
          {seriesShown(MAX_SERIES, series.length)}
        </span>
      )}
    </div>
  );
}

function EventPopoverQuickLinks({
  event,
  timeZone,
  onAction,
}: {
  event: RecordedEvent;
  timeZone?: string;
  onAction: () => void;
}) {
  const {
    dashboards,
    alertRules,
    applications,
    onFocusTimeWindow,
    onOpenEventDashboard,
    onOpenApplication,
    onOpenAlert,
  } = useWorkspaceOperations();

  const resolved = resolveEventTargets(event, dashboards, alertRules, applications);
  const primaryDash = resolved.primaryDashboard;
  const primaryAlert = resolved.relatedAlerts[0];
  const focusLabel = formatFocusWindowShort(resolved.focusWindow, timeZone);

  const hasAny = Boolean(
    (onOpenEventDashboard && primaryDash) ||
      (onFocusTimeWindow && resolved.focusWindow) ||
      (onOpenAlert && primaryAlert) ||
      (onOpenApplication && resolved.application),
  );
  if (!hasAny) return null;

  return (
    <div
      data-event-popover-actions=""
      style={{
        display: "flex",
        flexWrap: "wrap",
        gap: 5,
        marginTop: 7,
        paddingTop: 7,
        borderTop: "1px solid var(--gamma-border, rgba(128,128,128,0.22))",
      }}
    >
      {onOpenEventDashboard && primaryDash && (
        <button
          type="button"
          className={styles.eventTooltipNearbyBtn}
          title={`Open ${primaryDash.dashboard.title} focused on ${focusLabel ?? "event window"}`}
          onClick={(e) => {
            e.stopPropagation();
            onOpenEventDashboard(event, primaryDash.dashboard.id);
            onAction();
          }}
        >
          <LayoutDashboard size={11} aria-hidden="true" style={{ display: "inline", marginRight: 4, verticalAlign: "-1px" }} />
          Focus {primaryDash.dashboard.title}
          <ArrowUpRight size={10} aria-hidden="true" style={{ display: "inline", marginLeft: 3, verticalAlign: "-1px" }} />
        </button>
      )}
      {onFocusTimeWindow && resolved.focusWindow && (
        <button
          type="button"
          className={styles.eventTooltipNearbyBtn}
          title={`Zoom chart window to ${focusLabel ?? "event window"}`}
          onClick={(e) => {
            e.stopPropagation();
            onFocusTimeWindow(resolved.focusWindow!);
            onAction();
          }}
        >
          <CalendarClock size={11} aria-hidden="true" style={{ display: "inline", marginRight: 4, verticalAlign: "-1px" }} />
          Zoom {focusLabel ?? "window"}
        </button>
      )}
      {onOpenAlert && primaryAlert && (
        <button
          type="button"
          className={styles.eventTooltipNearbyBtn}
          title={`Open alert detail: ${primaryAlert.name}`}
          onClick={(e) => {
            e.stopPropagation();
            onOpenAlert(primaryAlert.id, primaryAlert.application ?? resolved.application);
            onAction();
          }}
        >
          <BellRing size={11} aria-hidden="true" style={{ display: "inline", marginRight: 4, verticalAlign: "-1px" }} />
          Alert
          <ArrowUpRight size={10} aria-hidden="true" style={{ display: "inline", marginLeft: 3, verticalAlign: "-1px" }} />
        </button>
      )}
      {onOpenApplication && resolved.application && (
        <button
          type="button"
          className={styles.eventTooltipNearbyBtn}
          title={`Open application ${formatApplicationRef(resolved.application)}`}
          onClick={(e) => {
            e.stopPropagation();
            onOpenApplication(resolved.application!);
            onAction();
          }}
        >
          <Layers size={11} aria-hidden="true" style={{ display: "inline", marginRight: 4, verticalAlign: "-1px" }} />
          {resolved.application.name}
          <ArrowUpRight size={10} aria-hidden="true" style={{ display: "inline", marginLeft: 3, verticalAlign: "-1px" }} />
        </button>
      )}
    </div>
  );
}

