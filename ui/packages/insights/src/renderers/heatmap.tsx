import { NO_DATA, seriesShown } from "../benign-states";
import { useObservationOwner } from "../observation-owner";
import { useId, useMemo, useState, type KeyboardEvent, type CSSProperties } from "react";
import { MetricDetails } from "../metric-tooltip-content";
import { ObservationDrilldowns } from "../observation-drilldowns";
import { isRestoringTooltipFocus } from "../tooltip-focus";
import { formatMetric, seriesName } from "../chart-data";
import { formatBounds } from "../units";
import { heatmapValueEm, heatmapValueGlyphs, useHeatmapValueFit } from "../heatmap-value-width";
import { TooltipSubWidget } from "../tooltip-widgets";
import { useEmbeddedWidget } from "../widget-presentation";
import { ObservationTooltip } from "../observation-tooltip";
import configStyles from "../chart-styles.module.css";
import styles from "../charts.module.css";
import type { DrilldownContext } from "../drilldown";
import { useAppliedFilter } from "../selection-state";
import { contextKey, metricContext, validTimestamp } from "../widget-context";
import type { Threshold, Widget } from "../schema";
import { EMPTY_OPTIONS, thresholdForValue, usePlotSize, type Point, type Series } from "../chart-renderer-shared";
import { cellInk, cellPaint } from "../status";
import { StatusChip, StatusGlyph } from "../status-chip";
import { displaySeriesNames } from "../series-display";
import { MAX_ROWS, critical, criticalStroke } from "./shared";
import { useReportAutoTileHeight } from "../auto-tile-height";
import { computeHeatmapIdealHeight } from "../status-grid-sizing";
import { useChartEntrance, useDataPopulation } from "../chart-entrance";
import chartEntrance from "../chart-entrance.module.css";

/** The value text a heatmap cell shows. Its width (heatmapValueEm) sizes the value so a long unit or number stays inside its cell. */
export function heatmapValueText(value: number | undefined, unit: Widget["unit"], decimals: number | undefined): string {
  return value === undefined ? NO_DATA : formatMetric(value, unit, false, decimals);
}

export const DEFAULT_HEATMAP_THRESHOLDS: Threshold[] = [
  { value: 0, status: "critical", label: "Unhealthy" },
  { value: 1, status: "ok", label: "Healthy" },
];

export function balancedHeatmapColumns(
  count: number,
  width: number,
  hasText = true,
) {
  const gap = width <= 340 ? 4 : 6;
  const minimum = hasText ? 120 : width <= 340 ? 48 : 64;
  const maximum = Math.max(1, Math.floor((width + gap) / (minimum + gap)));
  const cells = Math.max(1, Math.min(MAX_ROWS, count));
  return Math.ceil(cells / Math.ceil(cells / maximum));
}

export function thresholdRange(
  thresholds: readonly Threshold[],
  index: number,
  unit: string,
  decimals?: number,
) {
  if (thresholds.length === 1) return "All values";
  const axis = thresholds.map(threshold => threshold.value);
  if (index === 0) return `Below ${formatBounds([thresholds[1].value], unit, decimals, axis)[0]}`;
  const next = thresholds[index + 1];
  if (!next) return `≥ ${formatBounds([thresholds[index].value], unit, decimals, axis)[0]}`;
  const [from, to] = formatBounds([thresholds[index].value, next.value], unit, decimals, axis);
  return `≥ ${from} and < ${to}`;
}

export function Heatmap({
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
  const embedded = useEmbeddedWidget();
  const isApplied = useAppliedFilter();
  const { ref: cellsRef, width: cellsWidth } = usePlotSize();
  const entering = useChartEntrance({ disabled: embedded, anchor: cellsRef });
  const updating = useDataPopulation(series, { disabled: embedded || entering, anchor: cellsRef });
  const tooltipId = useId();
  // One tab stop for the grid: the focused cell keeps it, and the arrow keys move it, as status-grid does.
  const [keyboardIndex, setKeyboardIndex] = useState(0);
  const options = widget.options ?? EMPTY_OPTIONS;
  const thresholds = options.thresholds?.length
    ? options.thresholds
    : DEFAULT_HEATMAP_THRESHOLDS;
  const cells = useMemo(
    () =>
      series.slice(0, MAX_ROWS).map((entry, index) => {
        // A missing latest scrape is unknown, even if an older sample was healthy.
        const point = entry.points.reduce<Point | undefined>(
          (latest, current) =>
            validTimestamp(current.timestamp) &&
            (!latest || current.timestamp >= latest.timestamp)
              ? current
              : latest,
          undefined,
        );
        const value =
          typeof point?.value === "number" && Number.isFinite(point.value)
            ? point.value
            : undefined;
        return {
          name: seriesName(entry, index),
          key: contextKey(metricContext(entry, index, true)),
          source: entry,
          labels: entry.labels,
          point,
          value,
        };
      }),
    [series],
  );
  // Cells are kept by position and key: a reordered series closes its pinned panel, as before.
  const cellKeys = useMemo(() => cells.map((cell, index) => `${index}\u0000${cell.key}`), [cells]);
  const owner = useObservationOwner({
    enabled: options.showTooltip !== false && !embedded,
    retention: { keys: cellKeys },
  });
  const active = owner.active ? { ...owner.active, index: cellKeys.indexOf(owner.active.key) } : undefined;
  const selected = active ? cells[active.index] : undefined;
  const selectedThreshold =
    selected?.value === undefined
      ? undefined
      : thresholdForValue(selected.value, thresholds);
  // Short names for the heading; the full identity stays in Source details.
  const heatmapSubjects = useMemo(() => displaySeriesNames(series.slice(0, MAX_ROWS)), [series]);
  const cellSize = options.cellSize ?? "comfortable";
  const hasText = options.showLabels !== false || options.showValues !== false;
  // One value text per cell feeds the visible text, its width and both accessible names, so they cannot drift apart.
  const valueTexts = cells.map((cell) => heatmapValueText(cell.value, widget.unit, options.decimals));
  // The fit re-runs when the column count changes: the cells re-render after the ResizeObserver has already measured the old layout.
  const sizeAdjustedWidth = cellSize === "compact" ? cellsWidth * 1.25 : cellSize === "spacious" ? cellsWidth * 0.78 : cellsWidth;
  const columns = balancedHeatmapColumns(cells.length, sizeAdjustedWidth, hasText);
  const tabIndex = Math.min(keyboardIndex, cells.length - 1);
  const navigateCells = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    let next = index;
    if (event.key === "ArrowLeft") next--;
    else if (event.key === "ArrowRight") next++;
    else if (event.key === "ArrowUp") next -= columns;
    else if (event.key === "ArrowDown") next += columns;
    // Home and End stay with the open preview, which scrolls on them (Page Up/Down and Home/End are its documented keys).
    else return;
    event.preventDefault();
    next = Math.max(0, Math.min(cells.length - 1, next));
    setKeyboardIndex(next);
    cellsRef.current?.querySelectorAll<HTMLElement>("[data-heatmap-cell]")[next]?.focus();
  };
  useHeatmapValueFit(cellsRef, [columns, cellSize, options.showValues !== false, ...valueTexts].join("\u0000"));
  const idealHeight = useMemo(() => {
    if (!cells.length || cellsWidth <= 0) return undefined;
    return computeHeatmapIdealHeight({
      count: cells.length,
      width: cellsWidth,
      cellSize,
      hasText,
      showLegend: options.showLegend !== false,
      hasAxisLabels: Boolean(options.xAxisLabel || options.yAxisLabel),
    }).idealHeight;
  }, [cells.length, cellsWidth, cellSize, hasText, options.showLegend, options.xAxisLabel, options.yAxisLabel]);
  useReportAutoTileHeight(widget.id, idealHeight);
  return (
    <div className={configStyles.heatmap} data-cell-size={cellSize}>
      {(options.xAxisLabel || options.yAxisLabel) && (
        <div className={configStyles.heatmapAxisBar}>
          {options.yAxisLabel && <span className={configStyles.heatmapAxisLabel}>{options.yAxisLabel}</span>}
          {options.xAxisLabel && <span className={configStyles.heatmapAxisLabel}>{options.xAxisLabel}</span>}
        </div>
      )}
      <div
        ref={cellsRef}
        className={`${configStyles.cells} ${hasText ? "" : configStyles.colorOnlyCells}`}
        data-cell-size={cellSize}
        data-chart-entering={entering || undefined}
        data-chart-updating={updating}
        style={{
          gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))`,
        }}
        role="group"
        aria-label={`${widget.title} heatmap`}
      >
        {cells.map((cell, index) => {
          const threshold =
            cell.value === undefined
              ? undefined
              : thresholdForValue(cell.value, thresholds);
          const valueText = valueTexts[index];
          const valueStyle = { "--value-em": heatmapValueEm(valueText), "--value-glyphs": heatmapValueGlyphs(valueText) } as CSSProperties;
          // A cell with words carries the state's shape beside its name; a cell without them carries a frame instead.
          const level = threshold?.status;
          const mark = level === "warning" || level === "critical" ? <StatusGlyph status={level} color="currentColor" /> : null;
          const label = `${heatmapSubjects[index] ?? cell.name}: ${valueText}${threshold?.label ? ` · ${threshold.label}` : ""}`;
          const trigger = owner.trigger(cellKeys[index]);
          if (embedded)
            return (
              <div
                key={`${cell.name}-${index}`}
                role="img"
                aria-label={label}
                className={`${configStyles.cell} ${hasText ? "" : configStyles.colorOnlyCell}`}
                data-heatmap-cell=""
                data-status-stroke={hasText ? undefined : critical(threshold)}
                style={{
                  background: cellPaint(threshold) ?? "var(--gamma-surface-2, #efeeea)",
                  color:
                    options.textColor ??
                    (cellInk(threshold) ?? "var(--gamma-muted)"),
                  ...(hasText ? undefined : criticalStroke(threshold)),
                }}
              >
                {options.showLabels !== false && (
                  <span className={configStyles.cellName}>{cell.name}{mark}</span>
                )}
                {options.showValues !== false && (
                  <strong data-heatmap-value="" style={valueStyle}>{valueText}</strong>
                )}
              </div>
            );
          return (
            <button
              key={`${cell.name}-${index}`}
              type="button"
              className={`${configStyles.cell} ${chartEntrance.revealCell} ${hasText ? "" : configStyles.colorOnlyCell}`}
              data-heatmap-cell=""
              data-status-stroke={hasText ? undefined : critical(threshold)}
              style={{
                background: cellPaint(threshold) ?? "var(--gamma-surface-2, #efeeea)",
                color:
                  options.textColor ??
                  (cellInk(threshold) ?? "var(--gamma-muted)"),
                ...(hasText ? undefined : criticalStroke(threshold)),
              }}
              aria-label={label}
              data-filter-active={isApplied({ series: cell.name, labels: cell.labels, value: cell.value ?? null }) ? "" : undefined}
              aria-current={isApplied({ series: cell.name, labels: cell.labels, value: cell.value ?? null }) ? "true" : undefined}
              tabIndex={index === tabIndex ? 0 : -1}
              onKeyDown={(event) => navigateCells(event, index)}
              aria-describedby={
                active?.index === index && options.showTooltip !== false
                  ? tooltipId
                  : undefined
              }
              aria-pressed={
                options.showTooltip !== false
                  ? active?.index === index && active.pinned
                  : undefined
              }
              onPointerEnter={trigger.onPointerEnter}
              onPointerLeave={trigger.onPointerLeave}
              onFocus={(event) => {
                // Focus, including arrow-key movement, only sets the drilldown context.
                setKeyboardIndex(index);
                onContextChange?.({
                  series: cell.name,
                  labels: cell.labels,
                  value: cell.value ?? null,
                });
                // Returning focus to a cell after Escape must not reopen the preview it just closed; it still holds the focus.
                if (isRestoringTooltipFocus()) owner.holdFocus(event.currentTarget);
                else trigger.onFocus(event);
              }}
              onBlur={trigger.onBlur}
              onClick={(event) => {
                // A click, or Enter and Space which the browser turns into one, activates the cell and pins its panel.
                (onActivate ?? onContextChange)?.({
                  series: cell.name,
                  labels: cell.labels,
                  value: cell.value ?? null,
                });
                if (options.showTooltip === false) return;
                trigger.onClick(event);
              }}
            >
              {options.showLabels !== false && (
                <span className={configStyles.cellName}>{cell.name}{mark}</span>
              )}
              {options.showValues !== false && (
                <strong data-heatmap-value="" style={valueStyle}>{valueText}</strong>
              )}
            </button>
          );
        })}
      </div>
      {!embedded && selected && active && options.showTooltip !== false && (
        <ObservationTooltip
          id={tooltipId}
          anchor={active.anchor}
          avoidWidget
          pinned={active.pinned}
          onDismiss={owner.dismiss}
          onEnter={owner.panelEnter}
          onLeave={owner.panelLeave}
        >
          <MetricDetails
            widget={widget}
            series={selected.source}
            index={active.index}
            point={selected.point}
            unit={widget.unit}
            decimals={options.decimals}
            subject={heatmapSubjects[active.index]}
            seriesLabel={widget.title}
            description="Latest sample"
          >
            {selectedThreshold?.status ? (
              <StatusChip
                status={selectedThreshold.status}
                color={selectedThreshold.color}
                label={selectedThreshold.label ?? "Threshold matched"}
              />
            ) : (
              <span className={configStyles.tooltipStatus}>
                <i
                  style={{ background: cellPaint(selectedThreshold) ?? "var(--gamma-surface-2, #efeeea)" }}
                />
                {selectedThreshold?.label ??
                  (selectedThreshold ? "Threshold matched" : "Unknown")}
              </span>
            )}
            <span className={configStyles.tooltipRange}>
              {selectedThreshold
                ? thresholdRange(
                    thresholds,
                    thresholds.indexOf(selectedThreshold),
                    widget.unit,
                    options.decimals,
                  )
                : "The latest sample has no finite value"}
            </span>
          </MetricDetails>
          {options.tooltipView && (
            <TooltipSubWidget
              view={options.tooltipView}
              series={selected.source}
              seriesIndex={active.index}
              point={selected.point}
              unit={widget.unit}
              color={widget.color}
            />
          )}
          {!!widget.drilldowns?.length && (
            <ObservationDrilldowns
              widget={widget}
              context={{
                series: selected.name,
                labels: selected.labels,
                value: selected.value ?? null,
                timestamp: selected.point?.timestamp,
              }}
            />
          )}
        </ObservationTooltip>
      )}
      {options.showLegend !== false && (
        <div
          className={configStyles.thresholdLegend}
          aria-label="Heatmap thresholds"
        >
          {thresholds.map((threshold, index) => (
            <span key={threshold.value}>
              <i style={{ background: cellPaint(threshold) }} />
              <span>
                {threshold.label ||
                  formatMetric(
                    threshold.value,
                    widget.unit,
                    false,
                    options.decimals,
                  )}
                <small>{thresholdRange(thresholds, index, widget.unit, options.decimals)}</small>
              </span>
            </span>
          ))}
        </div>
      )}
      {series.length > MAX_ROWS && (
        <span className={styles.notice}>
          {seriesShown(MAX_ROWS, series.length)}. Narrow the query to see
          others.
        </span>
      )}
    </div>
  );
}
