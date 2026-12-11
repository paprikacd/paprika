"use client";

import { NO_DATA } from "../benign-states";
import { useEffect, useId, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { z } from "zod";
import { DEFAULT_HEATMAP_THRESHOLDS, EmptyState, MetricDetails, ObservationTooltip, seriesName, thresholdForValue } from "../chart-renderers";
import { thresholdInk, thresholdPaint } from "../status";
import { StatusChip, bandReading, statusStrokeLevel, statusStrokeStyle, useTrackSize } from "../status-chip";
import { formatMetricDetails, type Point, type Series } from "../chart-data";
import { formatBounds } from "../units";
import { compactSeriesLabels } from "../series-display";
import { occurrenceKeys } from "../tooltip-identity";
import { readTooltipPlacement } from "../tooltip-position";
import { TooltipSubWidget } from "../tooltip-widgets";
import { useObservationOwner } from "../observation-owner";
import { latestRaw } from "../chart-kit/latest";
import { truncationNote } from "../truncation";
import { useEmbeddedWidget } from "../widget-presentation";
import { getWidgetDefinition, registerWidgetPlugin, type WidgetRendererProps } from "../widget-registry";
import { Grid2X2 } from "lucide-react";
import styles from "./status-grid.module.css";
import { useReportAutoTileHeight } from "../auto-tile-height";
import { computeMonitorGridIdealHeight } from "../status-grid-sizing";

export const statusGridConfigSchema = z.strictObject({ maxSeries: z.number().int().min(1).max(2048).optional() });

/** The current status is the newest recorded sample, even when it is null. */
export function latestStatusPoint(series: Series): Point | undefined {
  return latestRaw(series.points);
}

export function StatusGrid({ widget, result, onContextChange, embedded }: WidgetRendererProps) {
  const config = statusGridConfigSchema.parse(widget.config ?? {}), parentEmbedded = useEmbeddedWidget();
  const interactive = !embedded && !parentEmbedded, detailsEnabled = interactive && widget.options?.showTooltip !== false;
  const id = useId(), wrapper = useRef<HTMLDivElement>(null), grid = useRef<HTMLDivElement>(null), scroll = useRef<HTMLDivElement>(null), footerRef = useRef<HTMLDivElement>(null);
  const [keyboardIndex, setKeyboardIndex] = useState(0);
  const [overflow, setOverflow] = useState(false);
  const [measuredWidth, setMeasuredWidth] = useState(0);
  const [snappedScrollMaxH, setSnappedScrollMaxH] = useState<number | undefined>(undefined);
  const all = result.series ?? [], selected = all.slice(0, config.maxSeries ?? 512);
  // Duplicate names get an occurrence suffix, so a pin on the second "api" never resolves to the first.
  const keys = occurrenceKeys(selected.map((entry, index) => seriesName(entry, index)));
  // The open cell is named by its series: a refresh keeps the preview or pin on the same monitor, following its cell.
  const owner = useObservationOwner({
    enabled: detailsEnabled,
    retention: { keys },
    locate: key => grid.current?.querySelector<HTMLButtonElement>(`[data-status-index="${keys.indexOf(key)}"]`) ?? null,
  });
  const density = widget.options?.cellSize ?? "compact";
  const maxFields = widget.options?.maxFields ?? 0;
  const sizing = measuredWidth > 0 && selected.length > 0
    ? computeMonitorGridIdealHeight({
        count: selected.length,
        width: measuredWidth,
        cellSize: density,
        maxFields,
        showLegend: widget.options?.showLegend !== false,
        maxPx: 430,
      })
    : undefined;
  useReportAutoTileHeight(widget.id, sizing?.idealHeight);
  useEffect(() => {
    const element = scroll.current, content = grid.current, host = wrapper.current;
    if (!element || !content || !host) return;
    let stopped = false;
    const measure = () => {
      if (stopped) return;
      const w = Math.round(element.clientWidth || host.clientWidth);
      if (w > 0) setMeasuredWidth(prev => (Math.abs(prev - w) <= 1 ? prev : w));
      const footerH = footerRef.current?.offsetHeight ?? 24;
      const avail = Math.max(0, host.clientHeight - footerH - 8);
      const isOver = avail > 0 && content.scrollHeight > avail + 1;
      setOverflow(isOver);
      if (isOver && w > 0 && selected.length > 0) {
        const s = computeMonitorGridIdealHeight({
          count: selected.length,
          width: w,
          cellSize: density,
          maxFields,
          showLegend: widget.options?.showLegend !== false,
        });
        const fullRows = Math.max(1, Math.floor((avail - 4 + s.gapY) / (s.rowHeight + s.gapY)));
        const snapped = fullRows * s.rowHeight + Math.max(0, fullRows - 1) * s.gapY + 4;
        setSnappedScrollMaxH(prev => (prev === snapped ? prev : snapped));
      } else {
        setSnappedScrollMaxH(prev => (prev === undefined ? prev : undefined));
      }
    };
    measure();
    let frame = requestAnimationFrame(() => { frame = requestAnimationFrame(measure); });
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measure);
    observer?.observe(host); observer?.observe(element); observer?.observe(content);
    return () => { stopped = true; cancelAnimationFrame(frame); observer?.disconnect(); };
  }, [result, config.maxSeries, density, maxFields, selected.length, widget.options?.showLegend]);
  // Cells share one CSS size, so the first measured cell gives the frame gate the real size.
  const cellSize = useTrackSize(grid, "[data-status-grid] > *", result);
  if (!selected.length) return <EmptyState />;
  const thresholds = widget.options?.thresholds?.length ? widget.options.thresholds : DEFAULT_HEATMAP_THRESHOLDS;
  // Short names for the visible labels, aria text and heading; the full identity stays in Source details.
  const names = compactSeriesLabels(selected);
  const cells = selected.map((entry, index) => {
    const point = latestStatusPoint(entry), value = typeof point?.value === "number" && Number.isFinite(point.value) ? point.value : undefined;
    return { entry, index, point, value, name: names[index], threshold: value === undefined ? undefined : thresholdForValue(value, thresholds) };
  });
  const active = owner.active ? { ...owner.active, index: keys.indexOf(owner.active.key) } : undefined;
  const current = active ? cells[active.index] : undefined;
  const tabIndex = Math.min(keyboardIndex, cells.length - 1);
  const navigate = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    let next = index;
    const columns = Math.max(1, getComputedStyle(grid.current!).gridTemplateColumns.split(/\s+/).filter(Boolean).length);
    if (event.key === "ArrowLeft") next--;
    else if (event.key === "ArrowRight") next++;
    else if (event.key === "ArrowUp") next -= columns;
    else if (event.key === "ArrowDown") next += columns;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = cells.length - 1;
    else return;
    event.preventDefault(); next = Math.max(0, Math.min(cells.length - 1, next)); setKeyboardIndex(next);
    grid.current?.querySelector<HTMLButtonElement>(`[data-status-index="${next}"]`)?.focus();
  };
  const counts = thresholds.map(threshold => ({ ...threshold, count: cells.filter(cell => cell.threshold === threshold).length }));
  const unknown = cells.filter(cell => cell.value === undefined).length;
  // Legend bounds share one formatter, so neighbouring thresholds never print the same text.
  const legendBounds = formatBounds(thresholds.map(threshold => threshold.value), widget.unit, widget.options?.decimals);
  const legendBound = (index: number) => `≥ ${legendBounds[index]}`;
  return <div ref={wrapper} className={styles.wrapper}>
    {interactive && <span className={styles.srOnly} id={`${id}-keys`}>Use arrow keys to navigate monitors, and Enter or Space to keep details open.</span>}
    <div ref={scroll} className={styles.scroll} style={snappedScrollMaxH ? { maxHeight: `${snappedScrollMaxH}px` } : undefined} role="region" aria-label={`${widget.title} monitor statuses`} tabIndex={interactive && overflow ? 0 : undefined} aria-describedby={overflow ? `${id}-overflow` : undefined} data-status-overflow={overflow || undefined}>
      <div ref={grid} className={styles.grid} data-status-grid data-cell-size={density} data-max-fields={maxFields}>
        {cells.map(cell => {
          const status = cell.value === undefined ? "Unknown" : bandReading(cell.threshold);
          const formattedVal = cell.value === undefined ? NO_DATA : formatMetricDetails(cell.value, widget.unit, widget.options?.decimals);
          const label = `${cell.name}: ${formattedVal} · ${status}`;
          const className = `${styles.cell} ${cell.value === undefined ? styles.unknown : ""} ${maxFields > 0 ? styles.cellCard : ""}`;
          const color = thresholdPaint(cell.threshold) ?? widget.color ?? "var(--gamma-chart-2)";
          const ink = cell.value === undefined ? "var(--gamma-ink)" : thresholdInk(cell.threshold);
          const style = cell.value === undefined ? undefined : { "--status-color": color, "--status-ink": ink, ...statusStrokeStyle(cell.threshold, cellSize) } as CSSProperties;
          const stroke = cell.value === undefined ? undefined : statusStrokeLevel(cell.threshold, cellSize);
          const content = maxFields > 0 ? (
            <>
              <span className={styles.cellName}>{cell.name}</span>
              {maxFields >= 2 && <span className={styles.cellValue}>{formattedVal}</span>}
              {maxFields >= 3 && <span className={styles.cellStatus}>{status}</span>}
            </>
          ) : null;
          if (!interactive) return <span key={cell.index} className={className} style={style} data-status-stroke={stroke} role="img" aria-label={label}>{content}</span>;
          const trigger = owner.trigger(keys[cell.index]);
          return <button key={cell.index} type="button" className={className} style={style} data-status-stroke={stroke} data-status-index={cell.index}
            data-status-value={cell.value ?? "unknown"} aria-label={label} aria-pressed={detailsEnabled ? active?.index === cell.index && active.pinned : undefined}
            aria-describedby={`${id}-keys${active?.index === cell.index ? ` ${id}` : ""}`} tabIndex={cell.index === tabIndex ? 0 : -1}
            onPointerEnter={trigger.onPointerEnter} onPointerLeave={trigger.onPointerLeave}
            onFocus={event => { setKeyboardIndex(cell.index); trigger.onFocus(event); }}
            onBlur={trigger.onBlur} onKeyDown={event => navigate(event,cell.index)}
            onClick={event => { onContextChange?.({ labels:cell.entry.labels, value:cell.value ?? null, series:seriesName(cell.entry, cell.index) }); trigger.onClick(event); }}>{content}</button>;
        })}
      </div>
    </div>
    <div ref={footerRef} className={styles.footer}>
      <span>{cells.length} {cells.length === 1 ? "monitor" : "monitors"}</span>
      {overflow && <span id={`${id}-overflow`}>Scroll to see all monitors</span>}
      {widget.options?.showLegend !== false && <div role="group" aria-label="Monitor status legend" className={styles.legend}>
        {counts.map((threshold, index) => <span key={index}>{threshold.status
          ? <StatusChip status={threshold.status} color={threshold.color} label={threshold.label ?? legendBound(index)} />
          : <><i style={{ background:thresholdPaint(threshold) }} />{threshold.label ?? legendBound(index)}</>} <b>{threshold.count}</b></span>)}
        <span><i className={styles.unknownKey} />Unknown <b>{unknown}</b></span>
      </div>}
      {all.length > cells.length && <span>Showing {cells.length} of {all.length}</span>}
      {truncationNote(result) && <span>{truncationNote(result)}</span>}
    </div>
    {current && active && <ObservationTooltip id={id} anchor={active.anchor} avoidWidget anchorOwnsHistoryKeys pinned={active.pinned} options={readTooltipPlacement(widget.options)} onDismiss={owner.dismiss}
      onEnter={owner.panelEnter} onLeave={owner.panelLeave}>
      <MetricDetails widget={widget} series={current.entry} index={current.index} point={current.point} unit={widget.unit} decimals={widget.options?.decimals} subject={current.name} seriesLabel={widget.title} description="Latest sample">
        {current.value === undefined
          ? <span>{NO_DATA}</span>
          : current.threshold?.status
            ? <StatusChip status={current.threshold.status} color={current.threshold.color} label={current.threshold.label} />
            : <span>{current.threshold?.label ?? "Observed"}</span>}
      </MetricDetails>
      {widget.options?.tooltipView && (
        <TooltipSubWidget
          view={widget.options.tooltipView}
          series={current.entry}
          seriesIndex={current.index}
          point={current.point}
          unit={widget.unit}
          color={thresholdPaint(current.threshold) ?? widget.color}
        />
      )}
    </ObservationTooltip>}
  </div>;
}

export function registerStatusGridPlugin() {
  if (!getWidgetDefinition("plugin", "status-grid")) registerWidgetPlugin({
    id:"status-grid", label:"Monitor status grid", description:"Compare the latest status of many monitors in a compact grid", dataKind:"metrics", render:StatusGrid,
    styleControls:["unit", "decimals", "legend", "tooltips"], defaultOptions:{ thresholds:DEFAULT_HEATMAP_THRESHOLDS }, defaultConfig:{ maxSeries:512 },
    icon: Grid2X2,
    capabilities: { thresholds: true, defaultStatusThresholds: true, colorFallback: "chart2" },
    configFields:[{key:"maxSeries",label:"Maximum monitors",kind:"number",min:1,max:2048,step:1,help:"Show up to this many returned series. Omitted monitors are counted below the grid."}],
    configSchema: statusGridConfigSchema,
  });
}
