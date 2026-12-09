import { NO_DATA, seriesShown } from "../benign-states";
import { ArrowUpRight } from "lucide-react";
import { ChartTable } from "../chart-table";
import { useState } from "react";
import { MetricDetails } from "../metric-tooltip-content";
import { ObservationDrilldowns } from "../observation-drilldowns";
import { formatMetric, formatMetricDetails, latestPoint, seriesName } from "../chart-data";
import { formatSharedScale } from "../units";
import { TooltipSubWidget } from "../tooltip-widgets";
import { ObservationDetails } from "../observation-tooltip";
import configStyles from "../chart-styles.module.css";
import styles from "../charts.module.css";
import contextStyles from "../widget-context.module.css";
import type { DrilldownContext } from "../drilldown";
import { useWidgetDrilldown } from "../widget-drilldown";
import { useAppliedFilter } from "../selection-state";
import { metricContext, validTimestamp } from "../widget-context";
import type { Widget } from "../schema";
import { thresholdForValue, type Series } from "../chart-renderer-shared";
import { thresholdInk, thresholdPaint } from "../status";
import { seriesSlot } from "../series-palette";
import { displaySeriesNames } from "../series-display";
import {
  barGaugeFraction,
  basicBarColors,
  buildGradientBarBackground,
  interpolateGradientColor,
  lcdSegmentColor,
} from "../bar-gauge-math";
import { MAX_ROWS } from "./shared";

export function MetricTable({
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
  const isApplied = useAppliedFilter();
  const openDrilldown = useWidgetDrilldown();
  const primaryDrilldown = openDrilldown && widget.drilldowns?.length ? widget.drilldowns[0] : undefined;
  const [hoveredRow, setHoveredRow] = useState<{
    index: number;
    entry: Series;
    anchor: HTMLTableRowElement;
  }>();
  // Focus only sets the drilldown context. A row is the applied filter when the dashboard's variables hold its selection.
  const activate = onActivate ?? onContextChange;
  const focusRow = (entry: Series, index: number) => onContextChange?.(metricContext(entry, index));
  const activateRow = (entry: Series, index: number) => activate?.(metricContext(entry, index));
  // Each row's extremes, and one display scale per column, so a column compares in one unit ("1.03 s" beside "1.21 s").
  const tableRows = series.slice(0, MAX_ROWS).map(entry => {
    let min = Infinity;
    let max = -Infinity;
    for (const point of entry.points)
      if (typeof point.value === "number" && Number.isFinite(point.value) && validTimestamp(point.timestamp)) {
        min = Math.min(min, point.value);
        max = Math.max(max, point.value);
      }
    return { entry, latest: latestPoint(entry), min, max };
  });
  const thresholds = widget.options?.thresholds;
  const tableDisplay = widget.options?.tableDisplay ?? (thresholds?.length ? "gauge" : "plain");
  const cellSize = widget.options?.cellSize ?? "comfortable";
  const allLatest = tableRows.map(row => row.latest?.value).filter((v): v is number => typeof v === "number" && Number.isFinite(v));
  const thresholdMax = thresholds?.length ? Math.max(...thresholds.map(t => t.value)) : 0;
  const dataMin = allLatest.length ? Math.min(...allLatest) : 0;
  const dataMax = allLatest.length ? Math.max(...allLatest) : 1;
  const gaugeMin = widget.options?.min ?? (dataMin < 0 ? dataMin * 1.05 : 0);
  const gaugeMax = widget.options?.max ?? Math.max(dataMax * 1.08, thresholdMax * 1.12, gaugeMin + 1);
  const gaugeSpan = Math.max(1e-9, gaugeMax - gaugeMin);
  const gradientBg = buildGradientBarBackground(thresholds);
  // One unit per column, chosen from its largest value; the authored decimals then apply to every scaled value.
  const columnLabels = (values: number[]) => formatSharedScale(values, widget.unit, { decimals: widget.options?.decimals });
  // Rows name themselves with the same compacted labels as the charts; the full identity stays in each row's title.
  const displayNames = displaySeriesNames(series.slice(0, MAX_ROWS));
  const latestLabels = columnLabels(tableRows.map(row => row.latest?.value ?? NaN));
  const minLabels = columnLabels(tableRows.map(row => row.min));
  const maxLabels = columnLabels(tableRows.map(row => row.max));
  const cellPadClass = cellSize === "compact" ? "py-0.5 text-[11px]" : cellSize === "spacious" ? "py-2.5 text-[13px]" : "";
  return (
    <div
      className={styles.tableWrap}
      tabIndex={0}
      role="region"
      aria-label={`${widget.title} data table`}
      data-table-display={tableDisplay}
      data-cell-size={cellSize}
    >
      <ChartTable className={styles.table} aria-label={widget.title}>
        <thead>
          <tr>
            <th scope="col">{widget.options?.yAxisLabel || "Series"}</th>
            <th scope="col" className={styles.numeric}>
              {widget.options?.xAxisLabel || "Latest valid"}
            </th>
            <th scope="col" className={styles.numeric}>
              Min
            </th>
            <th scope="col" className={styles.numeric}>
              Max
            </th>
            {primaryDrilldown && <th scope="col" className={styles.numeric} aria-label="Drill down" />}
          </tr>
        </thead>
        <tbody>
          {tableRows.map(({ entry, latest, min, max }, index) => {
            const name = displayNames[index];
            const fullName = seriesName(entry, index);
            const val = latest?.value;
            const hasVal = typeof val === "number" && Number.isFinite(val);
            const matchedThreshold = hasVal ? thresholdForValue(val, thresholds) : undefined;
            const barPaint = thresholdPaint(matchedThreshold) ?? widget.color ?? seriesSlot(index, widget.options?.palette);
            const fraction = hasVal ? barGaugeFraction(val, gaugeMin, gaugeMax) : 0;
            const basicColors = basicBarColors(barPaint);
            const gradientValueColor = hasVal ? interpolateGradientColor(fraction, thresholds) : undefined;
            const segments = 18;
            const litSegments = Math.round(fraction * segments);
            return (
              <tr
                key={`${fullName}-${index}`}
                onPointerEnter={(event) => {
                  if (
                    event.pointerType !== "touch" &&
                    widget.options?.tooltipView &&
                    widget.options.showTooltip !== false
                  )
                    setHoveredRow({
                      index,
                      entry,
                      anchor: event.currentTarget,
                    });
                }}
                onPointerLeave={() => setHoveredRow(undefined)}
                tabIndex={onContextChange ? 0 : undefined}
                data-filter-active={
                  isApplied(metricContext(entry, index)) ? "" : undefined
                }
                aria-current={
                  isApplied(metricContext(entry, index)) ? "true" : undefined
                }
                className={
                  onContextChange ? contextStyles.interactiveRow : undefined
                }
                onFocus={() => onContextChange && focusRow(entry, index)}
                onClick={(event) => {
                  // The series name is its own button: its click activates through onSelect, so the row must not repeat it.
                  if (!activate || !event.currentTarget.contains(event.target as Node) || (event.target as Element).closest("button")) return;
                  activateRow(entry, index);
                }}
                onKeyDown={(event) => {
                  if (
                    activate &&
                    event.target === event.currentTarget &&
                    (event.key === "Enter" || event.key === " ")
                  ) {
                    event.preventDefault();
                    activateRow(entry, index);
                  }
                }}
              >
                <td className={cellPadClass}>
                  <ObservationDetails
                    label={`Inspect series ${fullName}`}
                    enabled={widget.options?.showTooltip !== false}
                    onSelect={activate && widget.options?.showTooltip !== false ? () => activateRow(entry, index) : undefined}
                    selectOnFocus={false}
                    revision={entry}
                    externalAnchor={
                      hoveredRow?.index === index && hoveredRow.entry === entry
                        ? hoveredRow.anchor
                        : undefined
                    }
                    details={
                      <>
                        <MetricDetails widget={widget}
                          series={entry}
                          index={index}
                          point={latest}
                          unit={widget.unit}
                          decimals={widget.options?.decimals}
                        >
                          <span className={configStyles.tooltipRange}>
                            Minimum:{" "}
                            {Number.isFinite(min)
                              ? formatMetricDetails(min, widget.unit, widget.options?.decimals)
                              : NO_DATA}{" "}
                            · Maximum:{" "}
                            {Number.isFinite(max)
                              ? formatMetricDetails(max, widget.unit, widget.options?.decimals)
                              : NO_DATA}
                          </span>
                        </MetricDetails>
                        {widget.options?.tooltipView && (
                          <TooltipSubWidget
                            view={widget.options.tooltipView}
                            series={entry}
                            seriesIndex={index}
                            point={latest}
                            unit={widget.unit}
                            color={widget.color}
                          />
                        )}
                        {!!widget.drilldowns?.length && (
                          <ObservationDrilldowns widget={widget} context={metricContext(entry, index)} />
                        )}
                      </>
                    }
                  >
                    <span title={fullName}>{name}</span>
                  </ObservationDetails>
                </td>
                <td className={`${styles.numeric} ${cellPadClass}`} data-table-gauge-cell={tableDisplay}>
                  {tableDisplay === "gauge" ? (
                    <div className={configStyles.tableGaugeCell} data-gauge-size={cellSize}>
                      <div className={configStyles.tableGaugeTrack} aria-hidden="true">
                        <div
                          className={configStyles.tableBasicFill}
                          style={{
                            width: `${hasVal ? Math.max(fraction * 100, 2.5) : 0}%`,
                            background: basicColors.fill,
                            borderRightColor: basicColors.edge,
                          }}
                        />
                        {thresholds?.filter(t => t.value > gaugeMin && t.value < gaugeMax).map(t => (
                          <span
                            key={t.value}
                            className={configStyles.tableGaugeTick}
                            style={{ left: `${((t.value - gaugeMin) / gaugeSpan) * 100}%` }}
                          />
                        ))}
                      </div>
                      <strong className={configStyles.tableGaugeValue} style={{ color: barPaint }}>
                        {latestLabels[index]}
                      </strong>
                    </div>
                  ) : tableDisplay === "gradient-gauge" ? (
                    <div className={configStyles.tableGaugeCell} data-gauge-size={cellSize}>
                      <div className={configStyles.tableGaugeTrack} aria-hidden="true">
                        <div
                          className={configStyles.tableGradientFill}
                          style={{
                            background: gradientBg,
                            clipPath: `inset(0 ${(1 - (hasVal ? Math.max(fraction, 0.025) : 0)) * 100}% 0 0 round 2px)`,
                          }}
                        />
                      </div>
                      <strong className={configStyles.tableGaugeValue} style={{ color: gradientValueColor }}>
                        {latestLabels[index]}
                      </strong>
                    </div>
                  ) : tableDisplay === "lcd-gauge" ? (
                    <div className={configStyles.tableGaugeCell} data-gauge-size={cellSize}>
                      <div className={configStyles.tableLcdTrack} aria-hidden="true">
                        {Array.from({ length: segments }, (_, segIndex) => {
                          const segColor = lcdSegmentColor(segIndex, segments, gaugeMin, gaugeMax, thresholds, barPaint, thresholdForValue);
                          const activeSeg = segIndex < litSegments;
                          return (
                            <span
                              key={segIndex}
                              className={configStyles.tableLcdSegment}
                              data-lit={activeSeg || undefined}
                              style={{
                                background: activeSeg ? segColor : undefined,
                                boxShadow: activeSeg ? `0 0 4px color-mix(in srgb, ${segColor} 45%, transparent)` : undefined,
                                opacity: activeSeg ? 1 : 0.14,
                              }}
                            />
                          );
                        })}
                      </div>
                      <strong className={configStyles.tableGaugeValue} style={{ color: matchedThreshold ? barPaint : gradientValueColor }}>
                        {latestLabels[index]}
                      </strong>
                    </div>
                  ) : tableDisplay === "color-bg" && matchedThreshold ? (
                    <span
                      className={configStyles.tableColorBadge}
                      style={{
                        background: barPaint,
                        color: thresholdInk(matchedThreshold) ?? "#ffffff",
                      }}
                    >
                      {latestLabels[index]}
                    </span>
                  ) : (
                    <span style={matchedThreshold ? { color: barPaint, fontWeight: 600 } : undefined}>
                      {latestLabels[index]}
                    </span>
                  )}
                </td>
                <td className={`${styles.numeric} ${cellPadClass}`}>
                  {minLabels[index]}
                </td>
                <td className={`${styles.numeric} ${cellPadClass}`}>
                  {maxLabels[index]}
                </td>
                {primaryDrilldown && (
                  <td className={`${styles.numeric} ${cellPadClass}`}>
                    <button
                      type="button"
                      className={configStyles.tableDrilldownBtn}
                      title={`${primaryDrilldown.title} (${name})`}
                      aria-label={`${primaryDrilldown.title} for ${fullName}`}
                      onClick={(event) => {
                        event.stopPropagation();
                        openDrilldown?.(primaryDrilldown, metricContext(entry, index));
                      }}
                    >
                      <ArrowUpRight size={13} aria-hidden="true" />
                    </button>
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </ChartTable>
      {thresholds && thresholds.length > 0 && widget.options?.showLegend !== false && (
        <div className={configStyles.thresholdLegend} aria-label="Table thresholds" style={{ paddingTop: 4 }}>
          {thresholds.map((threshold) => (
            <span key={threshold.value}>
              <i style={{ background: thresholdPaint(threshold) }} />
              <span>
                {threshold.label || formatMetric(threshold.value, widget.unit, false, widget.options?.decimals)}
              </span>
            </span>
          ))}
        </div>
      )}
      {series.length > MAX_ROWS && (
        <p className={styles.notice}>
          {seriesShown(MAX_ROWS, series.length)}. Narrow the query to see
          others.
        </p>
      )}
    </div>
  );
}
