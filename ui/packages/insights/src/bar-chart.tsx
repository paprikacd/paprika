"use client";

// The bar renderer. chart-renderers.tsx re-exports it, so existing importers are unchanged.

import { NO_DATA, seriesShown } from "./benign-states";
import { useCallback, useId, useMemo } from "react";
import { barY } from "@tanstack/charts/bar";
import { focusNearestX } from "@tanstack/charts/focus";
import { decorative } from "@tanstack/charts/mark/decorative";
import { Chart } from "@tanstack/charts/react";
import { scaleBand } from "@tanstack/charts/scales/band";
import { scaleLinear } from "@tanstack/charts/scales/linear";
import { defineChart } from "@tanstack/charts/scene";
import { tooltip } from "@tanstack/charts/tooltip";
import { dateTimeFormat, formatMetric, formatMetricDetails, latestPoint, seriesName } from "./chart-data";
import { useChartEntrance } from "./chart-entrance";
import chartEntrance from "./chart-entrance.module.css";
import { WidgetFooterActions } from "./widget-footer";
import { widgetSeriesColors } from "./series-colors";
import {
  EMPTY_OPTIONS,
  MAX_SERIES,
  chartYAxisLayout,
  configuredTheme,
  gridDashArray,
  resolveChartDomain,
  responsiveChartTicks,
  themedPortal,
  thresholdForValue,
  usePlotSize,
  type Series,
} from "./chart-renderer-shared";
import styles from "./charts.module.css";
import { PlotHatchSvg, plotHatchFill } from "./plot-hatch";
import hatchStyles from "./plot-hatch.module.css";
import { usePlotTooltip } from "./plot-tooltip";
import type { Widget } from "./schema";
import { thresholdPaint } from "./status";
import { compactSeriesLabels } from "./series-display";
import { useWidgetPresentation } from "./widget-presentation";
import { useRovingLegend } from "./legend-roving";
import { metricContext, selectionContextReason } from "./widget-context";
import { useAppliedFilter } from "./selection-state";
import type { DrilldownContext } from "./drilldown";

/** One row per displayed series. A series with no valid sample keeps its row (`noData`), so TanStack reserves its band. */
type BarRow = {
  name: string;
  displayName: string;
  seriesIndex: number;
  label: string;
} & (
  | { noData: false; value: number; timestamp: number; color: string }
  // A plot datum needs a numeric timestamp. NaN is never read: TanStack emits no point for a no-data row.
  | { noData: true; value: null; timestamp: number; color: undefined }
);
const BAR_NO_AXIS_MARGIN = 8;

/** TanStack's default bar domain: zero-inclusive over the finite values, then niced to `count` ticks. */
function barDomain(values: readonly number[], count: number): [number, number] {
  let minimum = 0;
  let maximum = 0;
  for (const value of values) {
    minimum = Math.min(minimum, value);
    maximum = Math.max(maximum, value);
  }
  return scaleLinear().domain(minimum === maximum ? [0, 1] : [minimum, maximum]).nice(count).domain();
}

/** The count TanStack nices the y scale to (`resolveTickCount` in @tanstack/charts): the axis tick count, or
 * without an axis the default 48px spacing over the plot, clamped to 2 to 7 ticks. */
function barNiceCount(showAxis: boolean, axisTicks: number, height: number) {
  return showAxis ? axisTicks : Math.max(2, Math.min(7, Math.floor((height - 2 * BAR_NO_AXIS_MARGIN) / 48)));
}

export function BarChart({ widget, series, onContextChange, onActivate }: {
  widget: Widget;
  series: Series[];
  onContextChange?: (context: DrilldownContext) => void;
  onActivate?: (context: DrilldownContext) => void;
}) {
  const { ref, width, height } = usePlotSize();
  const { embedded, showAxis, descriptionId } = useWidgetPresentation();
  const entering = useChartEntrance({ disabled: embedded, anchor: ref });
  const hatch = useId();
  const emptyNoticeId = `${hatch}-empty`;
  const ticks = responsiveChartTicks(width, height);
  const options = widget.options ?? EMPTY_OPTIONS;
  const tooltipEnabled =
    !embedded && options.showTooltip !== false;
  const plotTooltip = usePlotTooltip(widget, series, tooltipEnabled, onContextChange, undefined, onActivate);
  const displayLabels = useMemo(() => compactSeriesLabels(series.slice(0, MAX_SERIES)), [series]);
  // Colours come from the whole result, so the bar of one service keeps its colour in every widget.
  const seriesColors = useMemo(() => widgetSeriesColors(series, widget), [series, widget]);
  const rows = useMemo(
    () =>
      series.slice(0, MAX_SERIES).map((entry, index): BarRow => {
        const base = {
          name: seriesName(entry, index),
          displayName: displayLabels[index],
          seriesIndex: index,
          label: String(index + 1),
        };
        const point = latestPoint(entry);
        if (!point)
          return { ...base, noData: true, value: null, timestamp: Number.NaN, color: undefined };
        return {
          ...base,
          noData: false,
          value: point.value,
          timestamp: point.timestamp,
          color:
            thresholdPaint(thresholdForValue(point.value, options.thresholds)) ??
            seriesColors[index].color,
        };
      }),
    [series, seriesColors, options.thresholds, displayLabels],
  );
  // A legend entry activates its series when the widget has selection bindings. Without them the legend stays a static list.
  const legendActivates = !!onActivate && !!widget.selectionBindings?.length;
  const legendRoving = useRovingLegend(rows.length);
  const isApplied = useAppliedFilter();
  const legendContexts = useMemo(() => rows.map(row => metricContext(series[row.seriesIndex], row.seriesIndex)), [rows, series]);
  const noDataRows = useMemo(() => rows.filter((row) => row.noData), [rows]);
  const values = useMemo(() => rows.flatMap((row) => (row.noData ? [] : [row.value])), [rows]);
  const domain = useMemo(
    () =>
      resolveChartDomain(
        rows.map((row) => ({
          name: row.name,
          labels: {},
          points: row.noData ? [] : [{ timestamp: row.timestamp, value: row.value }],
        })),
        options,
      ),
    [rows, options],
  );
  // The chart draws exactly the domain and ticks its labels were computed for, so each gridline shows its own value.
  const baseDomain = useMemo<[number, number]>(
    () => domain ?? barDomain(values, barNiceCount(showAxis, ticks.y, height)),
    [domain, values, showAxis, ticks.y, height],
  );
  const yAxis = useMemo(
    () => chartYAxisLayout(values, widget.unit, options.decimals, options.yAxisLabel, options.axisUnit, baseDomain, ticks.y),
    [values, widget.unit, options.decimals, options.yAxisLabel, options.axisUnit, baseDomain, ticks.y],
  );
  const { left: axisLeft, separateUnit, scale: yScale } = yAxis;
  const yDomain = yScale.domain;
  const rawGap = options.barGap;
  const bandPadding =
    rawGap === undefined
      ? 0.24
      : rawGap <= 1
        ? Math.max(0.06, Math.min(0.68, rawGap))
        : Math.max(0.06, Math.min(0.68, rawGap / 26));
  const barGapPx = Math.max(2, Math.round(bandPadding * 24));
  const barInset = Math.max(0, Math.min(8, Math.round(bandPadding * 10)));
  const isStacked = options.stacked === true;
  const xDomain = useMemo(() => rows.map((row) => row.label), [rows]);
  const definition = useMemo(
    () =>
      defineChart({
        marks: [
          barY(rows, {
            x: "label",
            y: "value",
            fill: (row) => (row.noData ? "none" : row.color),
            maxThickness: 48,
            radius: options.barRadius ?? 3,
            inset: barInset,
          }),
          // Decorative: it takes no focus or tooltip. The explicit y domain keeps its ends from changing the scale.
          ...(yDomain && noDataRows.length
            ? [
                decorative(
                  barY(noDataRows, {
                    id: "no-data",
                    x: "label",
                    y1: yDomain[0],
                    y2: yDomain[1],
                    fill: plotHatchFill(hatch),
                    maxThickness: 48,
                    radius: options.barRadius ?? 3,
                    inset: barInset,
                  }),
                ),
              ]
            : []),
        ],
        scales: {
          x: {
            scale: scaleBand().domain(xDomain).padding(bandPadding),
            axis: !showAxis
              ? false
              : {
                  label: options.xAxisLabel
                    ? { text: options.xAxisLabel, opacity: 1 }
                    : undefined,
                  line: false,
                  ticks: {
                    line: false,
                    format: (value: string) => {
                      const name =
                        rows.find((row) => row.label === value)?.displayName || value;
                      const characters = Math.max(
                        4,
                        Math.min(
                          16,
                          Math.floor(
                            (width - 70) / Math.max(1, rows.length) / 6,
                          ),
                        ),
                      );
                      return name.length > characters
                        ? `${name.slice(0, characters - 1)}…`
                        : name;
                    },
                  },
                  tickLabels: {
                    opacity: 1,
                    fontSize: 11,
                    thin: { minGap: 12, priority: "ends" },
                  },
                },
          },
          y: {
            scale: scaleLinear().domain(yDomain),
            nice: false,
            grid:
              options.showGrid === false
                ? false
                : {
                    // Stated opacity: the grid token is already quiet, and the chart library's default (0.11) hid it.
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
                    format: (value: number) =>
                      yScale.label(value, !separateUnit),
                  },
                  tickLabels: {
                    opacity: 1,
                    fontSize: 10.5,
                    thin: { minGap: 10, priority: "ends" },
                  },
                },
          },
        },
        margin: !showAxis
          ? { top: BAR_NO_AXIS_MARGIN, right: BAR_NO_AXIS_MARGIN, bottom: BAR_NO_AXIS_MARGIN, left: BAR_NO_AXIS_MARGIN }
          : {
              top: separateUnit ? 14 : height < 130 ? 4 : 8,
              right: 6,
              bottom: options.xAxisLabel ? 36 : 21,
              left: axisLeft,
            },
        clip: true,
        theme: configuredTheme(options),
        svgAnimation: false,
        focus: embedded ? false : tooltipEnabled ? focusNearestX : undefined,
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
                    point.datum.noData
                      ? ""
                      : `${point.datum.name}\nLatest valid sample · ${dateTimeFormat.format(new Date(point.datum.timestamp))}\n${formatMetricDetails(point.datum.value, widget.unit, options.decimals)}`,
                },
      }),
    [
      rows,
      noDataRows,
      yDomain,
      hatch,
      widget.unit,
      axisLeft,
      separateUnit,
      yScale,
      options,
      barInset,
      bandPadding,
      xDomain,
      width,
      height,
      showAxis,
      embedded,
      tooltipEnabled,
      plotTooltip.extension,
    ],
  );
  const positiveRows = useMemo(
    () => rows.filter((row): row is Extract<BarRow, { noData: false }> => !row.noData && row.value > 0),
    [rows],
  );
  const stackedTotal = useMemo(
    () => positiveRows.reduce((sum, row) => sum + row.value, 0),
    [positiveRows],
  );
  const noDataSentence =
    noDataRows.length === 1
      ? "1 series has no valid sample in this range."
      : noDataRows.length
        ? `${noDataRows.length} series have no valid sample in this range.`
        : "";
  const accessibleDescription = [
    embedded
      ? "Latest valid value for each series."
      : "Latest value for each series. Use arrow keys to explore values.",
    noDataSentence,
  ]
    .filter(Boolean)
    .join(" ");
  // An embedded chart is described by its sub-widget's text, so the notice gets a hidden node of its own.
  const associateDescription = useCallback(
    ({ svg }: { svg: SVGSVGElement }) => {
      const described = [descriptionId, noDataRows.length ? emptyNoticeId : ""].filter(Boolean).join(" ");
      if (described) svg.setAttribute("aria-describedby", described);
    },
    [descriptionId, emptyNoticeId, noDataRows.length],
  );
  return (
    <div className={styles.chart} data-series-count={rows.length} data-bar-stacked={isStacked || undefined} data-bar-gap={bandPadding}>
      <div
        className={`${styles.plot} ${chartEntrance.tanstackPlot}`}
        ref={ref}
        data-chart-entering={entering || undefined}
        onPointerMoveCapture={
          !isStacked && tooltipEnabled ? plotTooltip.onInteract : undefined
        }
        onPointerDownCapture={
          !isStacked && tooltipEnabled ? plotTooltip.onInteract : undefined
        }
        onKeyDownCapture={!isStacked && tooltipEnabled ? plotTooltip.onInteract : undefined}
        onFocusCapture={!isStacked && tooltipEnabled ? plotTooltip.onFocus : undefined}
        onBlurCapture={!isStacked && tooltipEnabled ? plotTooltip.onBlur : undefined}
        onPointerLeave={!isStacked && tooltipEnabled ? plotTooltip.onPointerLeave : undefined}
      >
        {isStacked && positiveRows.length > 0 ? (
          <div className="flex h-full w-full flex-col justify-center gap-3 px-2 py-2" role="group" aria-label={`${widget.title} stacked composition`}>
            <div className="flex items-baseline justify-between gap-2 text-[11px] text-[var(--gamma-muted)]">
              <span>{options.xAxisLabel || "Stacked composition"}</span>
              <strong className="font-semibold tabular-nums text-[var(--gamma-ink)]">
                Total {formatMetric(stackedTotal, widget.unit, false, options.decimals)}
              </strong>
            </div>
            <div
              className="flex w-full items-stretch"
              style={{
                height: Math.max(36, Math.min(68, Math.round(height * 0.42))),
                gap: `${barGapPx}px`,
              }}
            >
              {positiveRows.map((row) => {
                const share = stackedTotal > 0 ? (row.value / stackedTotal) * 100 : 0;
                const radius = options.barRadius ?? 4;
                const ctx = metricContext(series[row.seriesIndex], row.seriesIndex);
                return (
                  <button
                    key={row.seriesIndex}
                    type="button"
                    className="group relative flex min-w-[6px] cursor-pointer flex-col items-center justify-center overflow-hidden border-0 px-1.5 text-center transition-all duration-150 hover:brightness-105 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[var(--gamma-ink)]"
                    style={{
                      flexGrow: row.value,
                      flexBasis: 0,
                      backgroundColor: row.color,
                      borderRadius: `${radius}px`,
                      color: "#ffffff",
                    }}
                    title={`${row.name}: ${formatMetricDetails(row.value, widget.unit, options.decimals)} (${share.toFixed(1)}%)`}
                    aria-label={`${row.name}: ${formatMetricDetails(row.value, widget.unit, options.decimals)}, ${share.toFixed(1)}%`}
                    onClick={() => (onActivate ?? onContextChange)?.(ctx)}
                    onFocus={() => onContextChange?.(ctx)}
                  >
                    {share >= 14 && (
                      <span className="truncate text-[11px] font-semibold leading-tight drop-shadow-[0_1px_1px_rgba(0,0,0,0.35)]">
                        {row.displayName}
                      </span>
                    )}
                    {share >= 10 && (
                      <span className="tabular-nums text-[10px] font-medium opacity-95 drop-shadow-[0_1px_1px_rgba(0,0,0,0.35)]">
                        {share.toFixed(0)}%
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2 text-[10.5px] text-[var(--gamma-muted)] tabular-nums">
              <span>0%</span>
              <span>25%</span>
              <span>50%</span>
              <span>75%</span>
              <span>100%</span>
            </div>
          </div>
        ) : (
          <>
            {showAxis && separateUnit && <span className={styles.axisUnit} title={yScale.unit} data-chart-axis-unit>{yScale.unit}</span>}
            <Chart
              definition={definition}
              height={height}
              width={width}
              style={{ width: "100%", maxWidth: "100%" }}
              ariaLabel={widget.title}
              tabIndex={embedded ? -1 : undefined}
              onRender={embedded ? associateDescription : plotTooltip.onRender}
              onFocusChange={tooltipEnabled ? plotTooltip.onFocusChange : undefined}
              onSelect={tooltipEnabled || onActivate ? plotTooltip.onSelect : undefined}
              ariaDescription={accessibleDescription}
            />
            {noDataRows.length > 0 && <PlotHatchSvg id={hatch} />}
            {embedded && noDataRows.length > 0 && <span id={emptyNoticeId} className={styles.srOnly}>{noDataSentence}</span>}
          </>
        )}
      </div>
      {(options.showLegend !== false || !embedded) && <div className={styles.chartFooter} data-chart-footer>
      {options.showLegend !== false && (
        <div className={`${styles.legend} ${styles.barLegend}`} role="list" aria-label="Latest values by category" tabIndex={legendActivates ? undefined : 0}>
          {rows.map((row, index) => {
            const name = row.displayName === row.name ? row.name : <><span aria-hidden="true">{row.displayName}</span><span className={styles.srOnly}>{row.name}</span></>;
            const content = row.noData ? (
              <>
                <span className={`${hatchStyles.hatch} ${hatchStyles.swatch} ${styles.noDataKey}`} aria-hidden="true" />
                <span className={styles.legendName}>{name}</span>
                <span className={`${styles.legendValue} ${styles.noDataValue}`}>{NO_DATA}</span>
              </>
            ) : (
              <>
                <span className={styles.swatch} aria-hidden="true" style={{ background: row.color }} />
                <span className={styles.legendName}>{name}</span>
                <span className={styles.legendValue} aria-label={`${row.name}, latest valid sample: ${formatMetricDetails(row.value, widget.unit, options.decimals)} at ${new Date(row.timestamp).toISOString()}`} data-legend-value={row.value} data-legend-timestamp={row.timestamp}>{formatMetric(row.value, widget.unit, false, options.decimals)}</span>
              </>
            );
            const noDataAttribute = row.noData ? row.name : undefined;
            if (legendActivates) {
              const reason = selectionContextReason(widget.selectionBindings, legendContexts[index]);
              return (
                <span className={`${styles.legendItem} ${styles.legendAction}`} role="listitem" key={row.seriesIndex} data-no-data-series={noDataAttribute}>
                  <button
                    type="button"
                    ref={legendRoving.ref(index)}
                    className={styles.legendButton}
                    tabIndex={index === legendRoving.tabStop ? 0 : -1}
                    aria-disabled={reason ? "true" : undefined}
                    aria-describedby={reason ? `${hatch}-legend-${index}` : undefined}
                    title={reason ?? `Filter: ${row.name}`}
                    data-filter-active={isApplied(legendContexts[index]) ? "" : undefined}
                    aria-current={isApplied(legendContexts[index]) ? "true" : undefined}
                    onFocus={legendRoving.onFocus(index)}
                    onClick={() => { if (!reason) onActivate?.(legendContexts[index]); }}
                    onKeyDown={legendRoving.onKeyDown(index)}
                  >
                    {content}
                  </button>
                  {reason && <span id={`${hatch}-legend-${index}`} hidden>{reason}</span>}
                </span>
              );
            }
            return (
              <span className={styles.legendItem} role="listitem" key={row.seriesIndex} title={row.name} data-no-data-series={noDataAttribute}>
                {content}
              </span>
            );
          })}
        </div>
      )}
      {!embedded && <WidgetFooterActions widget={widget} inspect={series} />}
      </div>}
      {plotTooltip.panel}
      {series.length > MAX_SERIES && (
        <span className={styles.notice} role="status">
          {seriesShown(MAX_SERIES, series.length)}
        </span>
      )}
    </div>
  );
}
