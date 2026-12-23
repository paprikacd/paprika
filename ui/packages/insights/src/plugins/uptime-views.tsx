"use client";

import { useId, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";
import { z } from "zod";
import { EmptyState, MetricDetails, ObservationTooltip } from "../chart-renderers";
import { cellPaint, thresholdPaint } from "../status";
import { StatusChip, bandReading, statusStrokeLevel, statusStrokeStyle, useTrackSize } from "../status-chip";
import { seriesName, type Series } from "../chart-data";
import { compactSeriesLabels, preferredSeriesLabel } from "../series-display";
import type { Threshold } from "../schema";
import { truncationNote } from "../truncation";
import { useEmbeddedWidget } from "../widget-presentation";
import { getWidgetDefinition, registerWidgetPlugin, type WidgetRendererProps } from "../widget-registry";
import { CalendarDays, ChartNoAxesCombined } from "lucide-react";
import { UTC_DAY, uptimeObservations, type ObservationDay } from "./uptime-observations";
import { occurrenceKeys } from "../tooltip-identity";
import { readTooltipPlacement } from "../tooltip-position";
import { TooltipSubWidget } from "../tooltip-widgets";
import { useObservationOwner } from "../observation-owner";
import styles from "./uptime-views.module.css";
import { formatBounds } from "../units";
import { seriesShown } from "../benign-states";

const configSchema = z.strictObject({ maxDays: z.number().int().min(7).max(366).optional(), maxSeries: z.number().int().min(1).max(24).optional() });
export const defaultThresholds: Threshold[] = [{ value: 0, status: "critical", label: "Down" }, { value: 1, status: "ok", label: "Up" }];
const dayText = (day: number) => new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric", timeZone: "UTC" }).format(new Date(day * UTC_DAY));
const monthText = (day: number) => new Intl.DateTimeFormat(undefined, { year: "numeric", month: "long", timeZone: "UTC" }).format(new Date(day * UTC_DAY));
/**
 * The stable identity of an open day: its series key and UTC day, so a refresh re-finds it. Series with the same name
 * get occurrence keys (`api`, `api#2`), so a pin cannot move to a neighbour that shares the name.
 */
const dayIdentity = (rowKey: string, day: number) => `${rowKey}|${day}`;
/** Finds the open day by identity in the current rows: its row, its index in the row, and its day. */
function locateDay(data: { rows: readonly { entry: Series; days: readonly ObservationDay[] }[] }, rowKeys: readonly string[], key: string) {
  for (let row = 0; row < data.rows.length; row++) {
    const { entry, days } = data.rows[row];
    const index = days.findIndex(day => dayIdentity(rowKeys[row], day.day) === key);
    if (index >= 0) return { entry, row, index, day: days[index] };
  }
  return undefined;
}
const stateText = (day: ObservationDay) => day.kind === "unknown" ? "No recorded value" : day.kind === "mixed" ? "Mixed or incomplete observations" : bandReading(day.threshold);

function UptimeView({ widget, result, onContextChange, embedded, calendar }: WidgetRendererProps & { calendar: boolean }) {
  const config = configSchema.parse(widget.config ?? {});
  const source = useMemo(() => result.series ?? [], [result.series]);
  const thresholds = widget.options?.thresholds?.length ? widget.options.thresholds : defaultThresholds;
  // The legend prints each bound through the widget unit and decimal places, like every other reading the view shows.
  const legendBound = (value: number) => `≥ ${formatBounds([value], widget.unit, widget.options?.decimals, thresholds.map(threshold => threshold.value))[0]}`;
  const data = useMemo(() => uptimeObservations(source, thresholds, config.maxDays ?? 90, config.maxSeries ?? (calendar ? 1 : 8)), [source, thresholds, config.maxDays, config.maxSeries, calendar]);
  const parentEmbedded = useEmbeddedWidget(), interactive = !embedded && !parentEmbedded, detailsEnabled = interactive && widget.options?.showTooltip !== false;
  const id = useId(), root = useRef<HTMLDivElement>(null);
  const [focusKey, setFocusKey] = useState("0-0");
  const rowKeys = useMemo(() => occurrenceKeys(data.rows.map(({ entry }, row) => seriesName(entry, row))), [data]);
  // A day is named by its series and UTC day, so a refresh keeps an open day open and re-anchors it to its cell.
  const dayKeys = useMemo(() => data.rows.flatMap((row, index) => row.days.map(day => dayIdentity(rowKeys[index], day.day))), [data, rowKeys]);
  const owner = useObservationOwner({
    enabled: detailsEnabled,
    retention: { keys: dayKeys },
    locate: key => {
      const found = locateDay(data, rowKeys, key);
      return found ? root.current?.querySelector<HTMLButtonElement>(`[data-uptime-key="${found.row}-${found.index}"]`) ?? null : null;
    },
  });
  const active = owner.active;
  // Frames need room: the measured track gives each cell's width, so narrow days stay unframed and keep their fill.
  const track = useTrackSize(root, "[data-uptime-track]", result);
  if (!data.rows.length) return <EmptyState />;
  // A lone series has no peers to compare labels with, so its generated name is shortened to its own preferred label.
  const names = data.rows.length === 1 ? [preferredSeriesLabel(data.rows[0].entry)] : compactSeriesLabels(data.rows.map(row => row.entry));
  const located = detailsEnabled && active ? locateDay(data, rowKeys, active.key) : undefined;
  const open = located && active ? { entry: located.entry, index: located.row, day: located.day, anchor: active.anchor, pinned: active.pinned } : undefined;
  const frameSize = (row: number) => {
    if (!track) return undefined;
    const count = data.rows[row].days.length;
    if (calendar) { const width = (track.width - 18) / 7; return { width, height: width }; }
    return { width: (track.width - (count - 1) * 2) / count, height: track.height };
  };
  const key = (row: number, day: number) => `${row}-${day}`;
  // The open day is matched by its row and UTC day number, which a refresh keeps even when the cell index moves.
  const isOpen = (row: number, day: ObservationDay) => open !== undefined && open.index === row && open.day.day === day.day;
  const navigate = (event: KeyboardEvent<HTMLButtonElement>, row: number, index: number) => {
    let nextRow = row, nextIndex = index;
    if (event.key === "ArrowLeft") nextIndex--;
    else if (event.key === "ArrowRight") nextIndex++;
    else if (event.key === "ArrowUp") { if (calendar) nextIndex -= 7; else nextRow--; }
    else if (event.key === "ArrowDown") { if (calendar) nextIndex += 7; else nextRow++; }
    else return;
    event.preventDefault(); nextRow = Math.max(0, Math.min(data.rows.length - 1, nextRow));
    nextIndex = Math.max(0, Math.min(data.rows[nextRow].days.length - 1, nextIndex));
    const next = key(nextRow, nextIndex); setFocusKey(next); root.current?.querySelector<HTMLButtonElement>(`[data-uptime-key="${next}"]`)?.focus();
  };
  const cell = (entry: Series, day: ObservationDay, row: number, index: number) => {
    const name = names[row], state = stateText(day), label = `${name} · ${dayText(day.day)} UTC · ${state} · ${day.count} recorded samples`;
    const color = day.kind === "observed" ? day.color ?? widget.color ?? "var(--gamma-accent)" : undefined;
    const mixedTint = day.kind === "mixed" && day.color
      ? {
          backgroundImage: `repeating-linear-gradient(-45deg, ${day.color}, ${day.color} 4px, color-mix(in srgb, ${day.color} 48%, var(--gamma-surface)) 4px, color-mix(in srgb, ${day.color} 48%, var(--gamma-surface)) 8px)`,
          borderColor: day.color,
        }
      : {};
    const className = `${styles.cell} ${styles[day.kind]}`;
    const size = frameSize(row);
    const stroke = day.kind === "observed" ? statusStrokeLevel(day.threshold, size) : undefined;
    const cellStyle = { backgroundColor: color, ...mixedTint, ...(day.kind === "observed" ? statusStrokeStyle(day.threshold, size) : {}) } as CSSProperties;
    if (!interactive) return <span key={day.day} className={className} title={label} data-status-stroke={stroke} style={cellStyle} />;
    const [focusedRow, focusedIndex] = focusKey.split("-").map(Number);
    const tabKey = data.rows[focusedRow]?.days[focusedIndex] ? focusKey : "0-0";
    const trigger = owner.trigger(dayIdentity(rowKeys[row], day.day));
    return <button key={day.day} type="button" data-uptime-key={key(row,index)} data-uptime-day={day.day} data-uptime-state={day.kind} aria-label={label} aria-describedby={`${id}-help${isOpen(row, day) ? ` ${id}` : ""}`} aria-pressed={detailsEnabled ? isOpen(row, day) && open?.pinned : undefined} tabIndex={tabKey === key(row,index) ? 0 : -1} className={className} data-status-stroke={stroke} style={cellStyle}
      onPointerEnter={trigger.onPointerEnter} onPointerLeave={trigger.onPointerLeave}
      onFocus={event => { setFocusKey(key(row,index)); trigger.onFocus(event); }}
      onBlur={trigger.onBlur} onKeyDown={event => navigate(event,row,index)}
      onClick={event => { onContextChange?.({ labels: entry.labels, value: typeof day.latest?.value === "number" && Number.isFinite(day.latest.value) ? day.latest.value : null, series: name }); trigger.onClick(event); }} />;
  };
  return <div className={styles.root} ref={root}>
    <span className={styles.srOnly} id={`${id}-help`}>Use arrow keys to move between days. Enter pins details; Escape closes them.</span>
    <div className={styles.scroll} role="region" aria-label={`${widget.title} observations`} tabIndex={interactive ? 0 : undefined}>
      {data.rows.map(({entry,days}, row) => <section key={row} className={calendar ? styles.calendarRow : styles.timelineRow} style={{"--uptime-days": days.length} as CSSProperties}>
        <div className={styles.rowHead}><strong title={seriesName(entry,row)}>{names[row]}</strong>{!calendar && <span>Latest displayed day: {stateText(days.at(-1)!)}</span>}</div>
        {calendar ? <div className={styles.months}>{Array.from(new Set(days.map(day => monthText(day.day)))).map(month => {
          const monthDays = days.map((day,index) => ({ day,index })).filter(item => monthText(item.day.day) === month);
          const date = new Date(monthDays[0].day.day * UTC_DAY), firstWeekday = new Date(Date.UTC(date.getUTCFullYear(), date.getUTCMonth(), 1)).getUTCDay();
          const offset = firstWeekday + date.getUTCDate() - 1;
          return <div className={styles.month} key={month}><span className={styles.monthTitle}>{month}</span><div className={styles.calendarGrid} data-uptime-track="">{Array.from({length: offset}, (_,index) => <span key={`pad-${index}`} aria-hidden="true" />)}{monthDays.map(item => cell(entry,item.day,row,item.index))}</div></div>;
        })}</div> : <><div className={styles.timeline} data-uptime-track="">{days.map((day,index) => cell(entry,day,row,index))}</div><div className={styles.axis}><span>{dayText(days[0].day)}</span><span>{dayText(days.at(-1)!.day)} UTC</span></div></>}
      </section>)}
    </div>
    <div className={styles.footer}>{widget.options?.showLegend !== false && <div className={styles.legend} role="group" aria-label="Recorded day legend">{thresholds.map((threshold,index) => <span key={index}>{threshold.status ? <StatusChip status={threshold.status} color={threshold.color} label={threshold.label ?? legendBound(threshold.value)} /> : <><i style={{ background: cellPaint(threshold) }} />{threshold.label ?? legendBound(threshold.value)}</>}</span>)}<span><i className={styles.mixed} />Mixed / incomplete</span><span><i className={styles.unknown} />No recorded value</span></div>}<span>Recorded observations · UTC days</span><span>Not a measured uptime percentage</span>{data.truncatedDays && <span>Showing latest {config.maxDays ?? 90} days</span>}{data.truncatedSeries && <span>{seriesShown(data.rows.length, source.length)}</span>}{truncationNote(result) && <span>{truncationNote(result)}</span>}</div>
    {open && <ObservationTooltip id={id} anchor={open.anchor} avoidWidget pinned={open.pinned} options={readTooltipPlacement(widget.options)} onDismiss={owner.dismiss} onEnter={owner.panelEnter} onLeave={owner.panelLeave}>
      <div className={styles.detail}><strong>{dayText(open.day.day)} UTC</strong>{open.day.kind === "observed" && open.day.threshold?.status ? <StatusChip status={open.day.threshold.status} color={open.day.threshold.color} label={open.day.threshold.label} /> : <span>{stateText(open.day)}</span>}<span>{open.day.count} recorded sample{open.day.count === 1 ? "" : "s"}{open.day.missing ? ` · ${open.day.missing} missing` : ""}</span><span>Samples do not establish availability for the full day.</span></div>
      {open.day.latest && <MetricDetails widget={widget} series={open.entry} index={open.index} point={open.day.latest} unit={widget.unit} decimals={widget.options?.decimals} subject={names[open.index]} seriesLabel={widget.title} description="Latest recorded sample that day" />}
      {widget.options?.tooltipView && (
        <TooltipSubWidget
          view={widget.options.tooltipView}
          series={open.entry}
          seriesIndex={open.index}
          point={open.day.latest}
          unit={widget.unit}
          color={thresholdPaint(open.day.threshold) ?? widget.color}
        />
      )}
    </ObservationTooltip>}
  </div>;
}

export function UptimeCalendar(props: WidgetRendererProps) { return <UptimeView {...props} calendar />; }
export function UptimeTimeline(props: WidgetRendererProps) { return <UptimeView {...props} calendar={false} />; }
export function registerUptimeViews() {
  const fields = [
    { key: "maxDays", label: "Maximum days", kind: "number" as const, min: 7, max: 366, step: 1, help: "Days between recorded samples, grouped in UTC." },
    { key: "maxSeries", label: "Maximum series", kind: "number" as const, min: 1, max: 24, step: 1 },
  ];
  if (!getWidgetDefinition("plugin", "uptime-calendar")) registerWidgetPlugin({ id: "uptime-calendar", label: "Uptime calendar", description: "Daily recorded observations in a UTC calendar; does not infer uptime", dataKind: "metrics", render: UptimeCalendar, defaultConfig: { maxDays: 90, maxSeries: 1 }, defaultOptions: { thresholds: defaultThresholds }, configFields: fields, configSchema, styleControls: ["unit", "decimals", "legend", "tooltips"], sizing: { mode: "fill", denseRoom: () => "calendar" }, icon: CalendarDays, capabilities: { thresholds: true, defaultStatusThresholds: true } });
  if (!getWidgetDefinition("plugin", "uptime-timeline")) registerWidgetPlugin({ id: "uptime-timeline", label: "Uptime timeline", description: "Daily recorded observations by series; does not infer uptime", dataKind: "metrics", render: UptimeTimeline, defaultConfig: { maxDays: 90, maxSeries: 8 }, defaultOptions: { thresholds: defaultThresholds }, configFields: fields, configSchema, styleControls: ["unit", "decimals", "legend", "tooltips"], icon: ChartNoAxesCombined, capabilities: { thresholds: true, defaultStatusThresholds: true } });
}
