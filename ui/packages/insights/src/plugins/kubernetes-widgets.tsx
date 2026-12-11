"use client";

import { useEffect, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from "react";
import type { DrilldownContext } from "../drilldown";
import { EmptyState } from "../chart-renderers";
import { formatMetricDetails } from "../chart-data";
import { getDensityRamp } from "../density-palette";
import { seriesSlot } from "../series-palette";
import { niceAxis, sharedScale } from "../units";
import { truncationNote } from "../truncation";
import type { WidgetRendererProps } from "../widget-registry";
import { MAX_THROTTLE_COLUMNS, resourceBarsConfigSchema, resourceGroups, resourceStrips, resourceTrendConfigSchema, throttleCells, throttleConfigSchema, type ThrottleColumn } from "./kubernetes-data";
import { MemoryRequestLedger } from "./memory-request-ledger";
import { sampleTime, text, useInlineSize, useObservations, useRoving, type Observation, type Observed, type RovingProps } from "./kubernetes-observations";
import "../lazy-style-boundary.css?kubernetes";
import styles from "./kubernetes.module.css";
import { NO_DATA } from "../benign-states";

/**
 * Renderers for the Kubernetes bars, throttle and trend widgets. Their styles are in kubernetes.module.css, which loads
 * with these lazily loaded renderers, not in the Insights first view. Every number goes through the shared formatters
 * and honours `decimals`. Hover, focus and click open the shared observation tooltip. Embedded copies are static images.
 * The placement treemap lives in kubernetes-placement.tsx.
 */

const HATCH: CSSProperties = { backgroundImage: "repeating-linear-gradient(135deg, var(--gamma-chart-hatch) 0 2px, transparent 2px 6px)" };

interface MarkProps {
  interactive: boolean;
  label: string;
  context: DrilldownContext;
  observed?: Observed;
  onActivate?: (context: DrilldownContext) => void;
  onContextChange?: (context: DrilldownContext) => void;
  className?: string;
  style?: CSSProperties;
  children?: ReactNode;
  /** The widget's single tab stop and arrow-key movement. A native button needs no `activate`. */
  keys?: RovingProps;
}

/** A mark that reports its context on activation and opens its observation. Embedded copies are static images. */
function Mark({ interactive, label, context, observed, onActivate, onContextChange, className, style, children, keys }: MarkProps) {
  if (!interactive) return <span role="img" aria-label={label} className={className} style={style}>{children}</span>;
  const trigger = observed?.trigger;
  return <button type="button" aria-label={label} data-observation={observed?.index} className={className} style={style}
    tabIndex={keys?.tabIndex} data-roving={keys?.["data-roving"]} onKeyDown={keys?.onKeyDown}
    onPointerEnter={trigger?.onPointerEnter} onPointerLeave={trigger?.onPointerLeave}
    onFocus={event => { keys?.onFocus(); onContextChange?.(context); trigger?.onFocus(event); }} onBlur={trigger?.onBlur}
    onClick={event => { (onActivate ?? onContextChange)?.(context); trigger?.onClick(event); }}>{children}</button>;
}

export function KubernetesResourceBars(props: WidgetRendererProps) {
  const config = resourceBarsConfigSchema.parse(props.widget.config ?? {});
  if (config.displayMode === "memory-request-ledger") {
    return <MemoryRequestLedger {...props} />;
  }
  return <KubernetesResourceBarsView {...props} />;
}

function KubernetesResourceBarsView({ widget, result, embedded, onActivate, onContextChange }: WidgetRendererProps) {
  const config = resourceBarsConfigSchema.parse(widget.config ?? {});
  const { model } = resourceGroups(result, config);
  const interactive = !embedded;
  const decimals = widget.options?.decimals;
  const showLimits = config.showLimits !== false, showValues = config.showValues !== false;
  const labelTheme = widget.options?.resourceLabelTheme ?? config.labelTheme ?? "editorial";
  const at = sampleTime(result.series);
  const groupList = useRef<HTMLDivElement>(null);
  // A tile shorter than every group shows the groups that fit and says how many it shows, rather than cutting a row.
  const [fit, setFit] = useState<number | null>(null);
  const groups = fit === null || fit >= model.groups.length ? model.groups : model.groups.slice(0, fit);
  const observations: Observation[] = groups.flatMap(group => {
    const cells: [string, number | null, number | null, number | null, string][] = [
      ["CPU", group.cpuUsage, group.cpuRequest, group.cpuLimit, "cores"],
      ["Memory", group.memoryUsage, group.memoryRequest, group.memoryLimit, "B"],
    ];
    return cells.flatMap(([name, usage, request, limit, unit]): Observation[] => {
      if (usage === null) return [];
      const labels = { [model.groupLabel]: group.name };
      const pct = request !== null && request > 0 ? `${Math.round((usage / request) * 100)}% of request` : "no request declared";
      const memberText = group.memberCount > 1 ? ` · aggregated across ${group.memberCount} workloads` : "";
      return [{
        key: `${group.name}|${name}`, subject: `${group.name} ${name}`, unit, description: `${name} usage (${pct})`,
        series: { name: group.name, labels, points: [{ timestamp: at, value: usage }] }, point: { timestamp: at, value: usage },
        detail: <span>Request {text(request, unit, decimals)} · Limit sum {limit !== null ? text(limit, unit, decimals) : "none declared"}{memberText}.</span>,
        context: { series: group.name, labels },
      }];
    });
  });
  const { root, observe, popover } = useObservations(observations, widget, interactive && widget.options?.showTooltip !== false);
  const roving = useRoving(root, observations.length);
  useGroupsThatFit(root, groupList, model.groups.length, setFit);
  if (!model.groups.length) return <EmptyState />;
  // Each resource scales to its largest value, so 50 millicores against 100 requested fills half the track. One is the
  // fallback only when nothing is positive.
  const maxOf = (pick: (g: (typeof model.groups)[number]) => (number | null)[]) => {
    const largest = Math.max(0, ...model.groups.flatMap(pick).filter((v): v is number => v !== null));
    return largest > 0 ? largest : 1;
  };
  const markKeys = (key: string) => { const index = observe(key)?.index; return index === undefined ? undefined : roving(index); };
  const scale = {
    cpu: maxOf(g => [g.cpuUsage, g.cpuRequest, g.cpuLimit]),
    memory: maxOf(g => [g.memoryUsage, g.memoryRequest, g.memoryLimit]),
  };
  const showPctBadge = labelTheme === "badge-pills" || labelTheme === "mono-terminal" || labelTheme === "high-contrast";
  const pctTone = (usage: number | null, request: number | null, limit: number | null): "critical" | "warning" | "ok" | "muted" => {
    if (usage === null || request === null || request <= 0) return "muted";
    if (limit !== null && limit > 0 && usage / limit >= 0.9) return "critical";
    const share = usage / request;
    if (share >= 1.05) return "critical";
    if (share >= 0.8) return "warning";
    return "ok";
  };

  // One line of text and one track per cell; theme adjusts typography, badges, and bar thickness.
  const cell = (name: string, group: string, usage: number | null, request: number | null, limit: number | null, max: number, unit: string, colour: string) => {
    const pct = usage !== null && request !== null && request > 0 ? Math.round((usage / request) * 100) : null;
    const tone = pctTone(usage, request, limit);
    return (
      <div className={styles.cell}>
        <span className={styles.cellHead}>
          <span className={styles.cellName} style={labelTheme === "accent-ink" ? { color: colour } : undefined}>{name}</span>
          {showValues && (
            <span className={styles.cellValue}>
              {text(usage, unit, decimals)}
              <span className={styles.ofRequest}> of {text(request, unit, decimals)}</span>
              {showPctBadge && pct !== null && (
                <span className={styles.pctBadge} data-tone={tone}>
                  {labelTheme === "mono-terminal" ? `[${pct}%]` : `${pct}%`}
                </span>
              )}
              {showLimits && limit === null && labelTheme === "badge-pills" && (
                <span className={styles.pctBadge} data-tone="muted">no lim</span>
              )}
            </span>
          )}
        </span>
        <div className={styles.track}>
          {usage === null
            ? <div className={styles.hatch} role="img" aria-label={`${group} ${name} usage: ${NO_DATA}`} />
            : <Mark interactive={interactive} label={`${group} ${name} usage ${text(usage, unit, decimals)}`} context={{ series: group, labels: { [model.groupLabel]: group } }}
                observed={observe(`${group}|${name}`)} keys={markKeys(`${group}|${name}`)} onActivate={onActivate} onContextChange={onContextChange}
                className={`${styles.mark} ${styles.fill}`} style={{ width: `${Math.min(100, (usage / max) * 100)}%`, background: colour }}>{null}</Mark>}
          {request !== null && <span aria-hidden className={styles.request} style={{ left: `${Math.min(100, (request / max) * 100)}%` }} />}
          {showLimits && limit !== null && <span aria-hidden className={styles.limit} style={{ left: `${Math.min(100, (limit / max) * 100)}%` }} />}
        </div>
      </div>
    );
  };
  return (
    <div ref={root} className={styles.widget} data-kubernetes="bars" data-label-theme={labelTheme}>
      <div ref={groupList} className={styles.groups}>
        {groups.map((group, idx) => (
          <div
            key={group.name}
            className={styles.group}
            style={labelTheme === "accent-ink" ? { "--group-accent": seriesSlot(idx % 6, widget.options?.palette) } as CSSProperties : undefined}
          >
            <div className={styles.groupMeta}>
              <span className={`${styles.truncate} ${styles.groupName}`}>{group.name}</span>
              {(group.memberCount > 1 || (group.subtitle && (labelTheme === "badge-pills" || labelTheme === "accent-ink" || labelTheme === "mono-terminal"))) && (
                <span className={styles.groupSub}>
                  {group.subtitle && <span>{group.subtitle}</span>}
                  {group.memberCount > 1 && <span className={styles.memberCount}>×{group.memberCount}</span>}
                </span>
              )}
            </div>
            {cell("CPU", group.name, group.cpuUsage, group.cpuRequest, group.cpuLimit, scale.cpu, "cores", seriesSlot(0, widget.options?.palette))}
            {cell("Memory", group.name, group.memoryUsage, group.memoryRequest, group.memoryLimit, scale.memory, "B", seriesSlot(1, widget.options?.palette))}
          </div>
        ))}
      </div>
      <div className={styles.footer}>
        <span>Grouped by {model.groupLabel}</span>
        {widget.options?.showLegend !== false && <span>Bar: usage · solid tick: request{showLimits ? " · dashed tick: limit sum" : ""}</span>}
        {groups.length < model.totalGroups && <span>Showing {groups.length} of {model.totalGroups}</span>}
        {truncationNote(result) && <span>{truncationNote(result)}</span>}
      </div>
      {popover}
    </div>
  );
}

/**
 * How many group rows fit the widget's height, or null when every row does. The widget fills its tile, so its height is
 * the tile's; the other parts (footer, gaps) keep their heights and the rest is for rows. A widget whose height follows
 * its content (the lab, an embed) always fits every row.
 */
function useGroupsThatFit(root: RefObject<HTMLDivElement | null>, list: RefObject<HTMLDivElement | null>, total: number, setFit: (fit: number | null) => void) {
  useEffect(() => {
    const widget = root.current, rows = list.current;
    if (!widget || !rows || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const heights = [...rows.children].map(row => (row as HTMLElement).offsetHeight);
      if (!heights.length || widget.clientHeight === 0) return;
      const inFlow = [...widget.children].filter(child => !["absolute", "fixed"].includes(getComputedStyle(child).position)) as HTMLElement[];
      const widgetGap = parseFloat(getComputedStyle(widget).rowGap) || 0, rowGap = parseFloat(getComputedStyle(rows).rowGap) || 0;
      const others = inFlow.filter(child => child !== rows).reduce((sum, child) => sum + child.offsetHeight, 0) + widgetGap * (inFlow.length - 1);
      const available = widget.clientHeight - others;
      const capacity = Math.max(1, Math.floor((available + rowGap) / (Math.max(...heights) + rowGap)));
      setFit(capacity >= total ? null : capacity);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(widget);
    for (const child of widget.children) observer.observe(child);
    return () => observer.disconnect();
  }, [root, list, total, setFit]);
}

/** The throttle grid: a name column of up to 7rem, a 4.5rem Total column, and time columns of at least 6 px plus a 1 px gap. */
const THROTTLE_FIXED = 112 + 72 + 2;
const THROTTLE_CELL = 7;
const MIN_THROTTLE_COLUMNS = 4;

export function KubernetesThrottleMatrix({ widget, result, embedded, onActivate, onContextChange }: WidgetRendererProps) {
  const config = throttleConfigSchema.parse(widget.config ?? {});
  const host = useRef<HTMLDivElement>(null);
  const width = useInlineSize(host);
  // The time columns that fit beside the name and Total columns at THROTTLE_CELL px each. A narrow tile groups more
  // samples per column rather than wrapping a row. Before the first measurement it draws the most columns.
  const fit = width === null ? MAX_THROTTLE_COLUMNS : Math.max(MIN_THROTTLE_COLUMNS, Math.floor((width - THROTTLE_FIXED) / THROTTLE_CELL));
  const { model } = throttleCells(result, config, fit);
  const [page, setPage] = useState(0);
  const interactive = !embedded;
  const decimals = widget.options?.decimals;
  const pages = Math.max(1, Math.ceil(model.totalRows / model.rowsPerPage));
  const current = Math.min(page, pages - 1);
  const rows = model.rows.slice(current * model.rowsPerPage, (current + 1) * model.rowsPerPage);
  const when = (c: ThrottleColumn) => (c.samples > 1 ? `${new Date(c.start).toISOString()} to ${new Date(c.end).toISOString()}` : new Date(c.timestamp).toISOString());
  const observations: Observation[] = rows.flatMap(row => row.cells.map((c): Observation => {
    const labels = { [model.groupLabel]: row.name };
    const reading = c.throttled === null ? NO_DATA : c.neutral ? "No CFS periods" : text(c.percent, "%", decimals);
    const counts = c.throttled !== null && !c.neutral && c.periods !== null
      ? ` · ${formatMetricDetails(c.throttled, "periods", decimals)} throttled of ${formatMetricDetails(c.periods, "periods", decimals)}${c.samples > 1 ? `, mean of ${c.paired} samples` : ""}`
      : "";
    return {
      key: `${row.name}|${c.timestamp}`, subject: row.name, unit: "%", description: c.samples > 1 ? when(c) : `Observed at ${when(c)}`,
      series: { name: row.name, labels, points: [{ timestamp: c.timestamp, value: c.percent }] }, point: { timestamp: c.timestamp, value: c.percent },
      detail: <span>{reading}{counts}</span>,
      context: { series: row.name, labels, value: c.percent },
    };
  }));
  const { root, observe, popover } = useObservations(observations, widget, interactive && widget.options?.showTooltip !== false);
  // Cells are a grid: left and right move in time, up and down move between rows on this page.
  const roving = useRoving(root, observations.length, model.columns.length);
  if (!model.rows.length) return <EmptyState />;
  const ramp = getDensityRamp(widget.options?.colorRamp);
  const colour = (percent: number | null, neutral: boolean, throttled: number | null): CSSProperties => {
    if (throttled === null) return HATCH;
    if (neutral || percent === null) return { background: "var(--gamma-chart-empty)" };
    const index = Math.min(ramp.length - 1, Math.round(Math.max(0, Math.min(1, percent / model.ceiling)) * (ramp.length - 1)));
    return { background: ramp[index] };
  };
  const columns = `repeat(${model.columns.length}, minmax(${THROTTLE_CELL - 1}px, 1fr))`;
  return (
    <div ref={root} className={styles.widget} data-kubernetes="throttle">
      <div ref={host} className={styles.matrix} style={{ gridTemplateColumns: `minmax(3rem,7rem) ${columns} 4.5rem` }}>
        {/* The group heading spans the label and time columns, so Total sits over the totals column. */}
        <span className={`${styles.muted} ${styles.truncate}`} style={{ gridColumn: `1 / span ${model.columns.length + 1}` }}>{model.groupLabel}</span>
        <span className={`${styles.muted} ${styles.total}`}>Total</span>
        {rows.map(row => (
          <div key={row.name} className={styles.row}>
            <span className={`${styles.truncate} ${styles.rowName}`}>{row.name}</span>
            {row.cells.map(c => {
              const label = `${row.name} at ${when(c)}: ${c.throttled === null ? NO_DATA : c.neutral ? "No CFS periods" : text(c.percent, "%", decimals)}`;
              const observed = observe(`${row.name}|${c.timestamp}`);
              return <Mark key={c.timestamp} interactive={interactive} label={label} context={{ series: row.name, labels: { [model.groupLabel]: row.name } }}
                observed={observed} keys={observed ? roving(observed.index) : undefined} onActivate={onActivate} onContextChange={onContextChange}
                className={`${styles.mark} ${styles.throttleCell}`} style={colour(c.percent, c.neutral, c.throttled)}>{null}</Mark>;
            })}
            <span className={styles.total}>{text(row.percent, "%", decimals)}</span>
          </div>
        ))}
      </div>
      <div className={styles.legendRow}>
        <span>Colour ceiling {text(model.ceiling, "%", decimals)} · hatched: no data · grey: no CFS periods</span>
        {truncationNote(result) && <span>{truncationNote(result)}</span>}
        {pages > 1 && <div className={styles.pager}>
          <button type="button" aria-label="Previous rows" disabled={current === 0} onClick={() => setPage(current - 1)}>Previous rows</button>
          <span>{current + 1} / {pages}</span>
          <button type="button" aria-label="Next rows" disabled={current >= pages - 1} onClick={() => setPage(current + 1)}>Next rows</button>
        </div>}
      </div>
      {popover}
    </div>
  );
}

const STRIP_HEIGHT = 72;
const STRIP_WIDTH = 600;

export function KubernetesResourceTrend({ widget, result, embedded }: WidgetRendererProps) {
  const config = resourceTrendConfigSchema.parse(widget.config ?? {});
  const { model } = resourceStrips(result, config);
  const interactive = !embedded;
  const decimals = widget.options?.decimals;
  const t0 = model.timestamps[0] ?? 0, t1 = model.timestamps[model.timestamps.length - 1] ?? 0;
  const x = (t: number) => (t1 > t0 ? ((t - t0) / (t1 - t0)) * STRIP_WIDTH : 0);
  const pal = widget.options?.palette;
  const strips = [
    { id: "cpu", title: "CPU", unit: "cores", lines: [["cpu-usage", seriesSlot(0, pal), true], ["cpu-request", "var(--gamma-muted)", false]] as const },
    { id: "memory", title: "Memory", unit: "B", lines: [["memory-usage", seriesSlot(1, pal), true], ["memory-request", "var(--gamma-muted)", false]] as const },
    ...(config.showNetwork !== false ? [{ id: "network", title: "Network", unit: "B/s", lines: [["network-rx", seriesSlot(2, pal), false], ["network-tx", seriesSlot(3, pal), false]] as const }] : []),
  ].filter(strip => strip.id !== "network" || strip.lines.some(([signal]) => model.lines[signal]));
  const byTime = new Map(Object.entries(model.lines).map(([signal, points]) => [signal, new Map((points ?? []).map(point => [point.timestamp, point.value]))]));
  const valueAt = (signal: string, timestamp: number) => byTime.get(signal)?.get(timestamp) ?? null;
  // One observation per strip and sample time: the hover column over each strip reads every line at that time.
  const observations: Observation[] = strips.flatMap(strip => model.timestamps.map((timestamp): Observation => {
    const labels = { strip: strip.id };
    const measured = strip.lines.find(([, , isMeasured]) => isMeasured)?.[0];
    const headline = measured ? valueAt(measured, timestamp) : null;
    return {
      key: `${strip.id}|${timestamp}`, subject: strip.title, unit: strip.unit, description: `Observed at ${new Date(timestamp).toISOString()}`,
      series: { name: strip.title, labels, points: [{ timestamp, value: headline }] }, point: { timestamp, value: headline },
      detail: <span className={styles.detailList}>{strip.lines.map(([signal]) => <span key={signal}>{signal.replace(/^[a-z]+-/, "")} {text(valueAt(signal, timestamp), strip.unit, decimals)}</span>)}</span>,
      context: { series: strip.title, labels, value: headline },
    };
  }));
  const { root, observe, popover } = useObservations(observations, widget, interactive && widget.options?.showTooltip !== false);
  // Columns are a grid: left and right move in time, up and down move between strips at the same time.
  const roving = useRoving(root, observations.length, model.timestamps.length);
  if (!model.timestamps.length) return <EmptyState />;
  const showRequested = config.showRequested !== false, fill = config.fill !== false;
  const spacing = model.timestamps.length > 1 ? STRIP_WIDTH / (model.timestamps.length - 1) : STRIP_WIDTH;
  return (
    <div ref={root} className={styles.widget} data-kubernetes="trend">
      {strips.map(strip => {
        const values = strip.lines.flatMap(([signal]) => (model.lines[signal] ?? []).map(p => p.value ?? 0));
        const axis = niceAxis([0, Math.max(1, ...values)], 3);
        const scale = sharedScale(values, strip.unit, { decimals, axis: axis.ticks });
        const y = (value: number) => STRIP_HEIGHT - (value / axis.domain[1]) * STRIP_HEIGHT;
        // Runs of consecutive samples. A missing sample ends a run, so neither the line nor the fill crosses a gap.
        const runs = (points: { timestamp: number; value: number | null }[]) => {
          const out: { timestamp: number; value: number }[][] = [];
          let open: { timestamp: number; value: number }[] | null = null;
          for (const point of points) {
            if (point.value === null) { open = null; continue; }
            if (!open) { open = []; out.push(open); }
            open.push({ timestamp: point.timestamp, value: point.value });
          }
          return out;
        };
        const line = (run: { timestamp: number; value: number }[]) => run.map((point, i) => `${i ? "L" : "M"}${x(point.timestamp).toFixed(1)} ${y(point.value).toFixed(1)}`).join(" ");
        const area = (run: { timestamp: number; value: number }[]) =>
          `${line(run)} L${x(run[run.length - 1].timestamp).toFixed(1)} ${STRIP_HEIGHT} L${x(run[0].timestamp).toFixed(1)} ${STRIP_HEIGHT} Z`;
        const latest = (signal: string) => { const points = model.lines[signal as keyof typeof model.lines] ?? []; for (let i = points.length - 1; i >= 0; i--) if (points[i].value !== null) return points[i].value; return null; };
        return (
          <div key={strip.id} className={styles.strip} data-trend-strip={strip.id}>
            <div className={styles.stripHead}>
              <span className={styles.stripTitle}>{strip.title}</span>
              <span className={styles.readings}>
                {strip.lines.map(([signal]) => <span key={signal}>{signal.replace(/^[a-z]+-/, "")} {text(latest(signal), strip.unit, decimals)}</span>)}
              </span>
            </div>
            <svg viewBox={`0 0 ${STRIP_WIDTH} ${STRIP_HEIGHT}`} width="100%" height={STRIP_HEIGHT} preserveAspectRatio="none" role={interactive ? "group" : "img"} aria-label={`${strip.title} over time`} className={styles.stripPlot}>
              <line x1={0} x2={STRIP_WIDTH} y1={STRIP_HEIGHT} y2={STRIP_HEIGHT} stroke="var(--gamma-chart-grid)" />
              {strip.lines.filter(([, , measured]) => measured || showRequested).map(([signal, colour, measured]) => {
                const segments = runs(model.lines[signal] ?? []);
                if (!segments.length) return null;
                const dashed = !measured;
                return <g key={signal}>
                  {measured && fill && segments.map(run => <path key={`fill-${run[0].timestamp}`} d={area(run)} fill={colour} fillOpacity={0.18} />)}
                  <path d={segments.map(line).join(" ")} fill="none" stroke={colour} strokeWidth={1.5} strokeDasharray={dashed ? "4 3" : undefined} vectorEffect="non-scaling-stroke" />
                </g>;
              })}
              {interactive && model.timestamps.map(timestamp => {
                const observed = observe(`${strip.id}|${timestamp}`);
                if (!observed) return null;
                const trigger = observed.trigger;
                const keys = roving(observed.index, event => trigger?.onClick(event));
                const reading = strip.lines.map(([signal]) => `${signal.replace(/^[a-z]+-/, "")} ${text(valueAt(signal, timestamp), strip.unit, decimals)}`).join(", ");
                // The hit area is centred on the sample and clipped to the plot, so the end columns stay inside the tile.
                const left = Math.max(0, x(timestamp) - spacing / 2), right = Math.min(STRIP_WIDTH, x(timestamp) + spacing / 2);
                return <rect key={timestamp} x={left} y={0} width={Math.max(0, right - left)} height={STRIP_HEIGHT} fill="transparent"
                  className={styles.svgMark} role="button" aria-label={`${strip.title} at ${new Date(timestamp).toISOString()}: ${reading}`}
                  data-observation={observed.index} tabIndex={keys.tabIndex} data-roving={keys["data-roving"]} onKeyDown={keys.onKeyDown}
                  onFocus={event => { keys.onFocus(); trigger?.onFocus(event); }} onBlur={trigger?.onBlur} onClick={trigger?.onClick}
                  onPointerEnter={trigger?.onPointerEnter} onPointerLeave={trigger?.onPointerLeave} />;
              })}
            </svg>
            <span className={styles.srOnly}>{strip.title} ticks: {axis.ticks.map(tick => scale.number(tick)).join(", ")}</span>
          </div>
        );
      })}
      {truncationNote(result) && <div className={styles.footer}>{truncationNote(result)}</div>}
      {popover}
    </div>
  );
}
