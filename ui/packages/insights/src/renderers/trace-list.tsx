import { NO_DATA } from "../benign-states";
import { ArrowUpRight } from "lucide-react";
import { ChartTable } from "../chart-table";
import { type ComponentProps, Fragment, lazy, type ReactNode, Suspense, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { prefetchModuleWhenIdle } from "../idle-prefetch";
import { useTraceFetcher } from "../trace-fetcher";
import { buildSyntheticSpans, TraceWaterfall } from "../trace-waterfall";
import { LazyPanelBoundary, retryableImport } from "../lazy-panel";
import type { TraceDialog as TraceDialogView } from "../trace-dialog";
import { formatMetric, formatMetricDetails, fullDateTimeFormat, timeFormat } from "../chart-data";
import { useEmbeddedWidget } from "../widget-presentation";
import { ObservationDetails } from "../observation-tooltip";
import { ObservationDrilldowns } from "../observation-drilldowns";
import configStyles from "../chart-styles.module.css";
import styles from "../charts.module.css";
import contextStyles from "../widget-context.module.css";
import type { DrilldownContext } from "../drilldown";
import { useWidgetDrilldown } from "../widget-drilldown";
import { useAppliedFilter } from "../selection-state";
import { traceContext, validTimestamp } from "../widget-context";
import type { Widget } from "../schema";
import { thresholdForValue } from "../chart-renderer-shared";
import { thresholdPaint } from "../status";
import { seriesSlot } from "../series-palette";
import { resolveTraceIcon, type TraceIconConfig } from "../trace-icons";
import { TraceSpanIcon } from "../trace-span-icon";
import { Trace, MAX_ROWS, statusReported } from "./shared";

// The waterfall is painted on first render by the waterfall view, so it is eager. The dialog that holds it loads on
// demand, when a trace is opened, and is warmed when the browser is idle. A failed load is contained by
// LazyPanelBoundary, and a failed warm-up is not kept (retryableImport).
const loadTraceDialog = retryableImport(() => import("../trace-dialog").then(({ TraceDialog }) => TraceDialog));
const TraceDialog = lazy(() => loadTraceDialog().then((View) => ({
  default: function TraceDialogForTrace({ trace, ...props }: Omit<ComponentProps<typeof TraceDialogView>, "fallbackSpans"> & { trace: Trace }) {
    return <View {...props} fallbackSpans={buildSyntheticSpans(trace)} />;
  },
})));

/** Trace ids the detail dialog can open. */
const TRACE_ID = /^[a-fA-F0-9]{12,64}$/;

export function TraceList({
  widget,
  traces,
  initialTraceId,
  emptyState,
  onContextChange,
  onActivate,
}: {
  widget: Pick<Widget, "title" | "options" | "drilldowns"> & { id?: string; description?: string };
  traces: (Trace & { httpCodes?: number[] })[];
  initialTraceId?: string;
  emptyState?: ReactNode;
  onContextChange?: (context: DrilldownContext) => void;
  onActivate?: (context: DrilldownContext) => void;
}) {
  const embedded = useEmbeddedWidget();
  const isApplied = useAppliedFilter();
  const openDrilldown = useWidgetDrilldown();
  const primaryDrilldown = !embedded && openDrilldown && widget.drilldowns?.length ? widget.drilldowns[0] : undefined;
  const [expandedTrace, setExpandedTrace] = useState(initialTraceId);
  const [selectedInlineId, setSelectedInlineId] = useState<string | undefined>(initialTraceId);
  const fetchTrace = useTraceFetcher();
  const list = useRef<HTMLDivElement>(null);
  const hintElement = useRef<HTMLParagraphElement>(null);
  const hintId = useId();
  const [overflow, setOverflow] = useState<"vertical" | "horizontal" | "both">();
  const traceView = widget.options?.traceView ?? "list";
  const colorMode = widget.options?.traceColorMode ?? "service";
  const palette = widget.options?.palette;
  const thresholds = widget.options?.thresholds;
  const iconConfig = useMemo<TraceIconConfig>(() => ({
    mode: widget.options?.traceIconMode,
    rules: widget.options?.traceIcons,
    faviconTemplate: widget.options?.traceFaviconTemplate,
  }), [widget.options?.traceIconMode, widget.options?.traceIcons, widget.options?.traceFaviconTemplate]);

  const servicePalette = useMemo(() => {
    const map = new Map<string, string>();
    for (const trace of traces) {
      const svc = trace.service || "Unknown service";
      if (!map.has(svc)) map.set(svc, seriesSlot(map.size, palette));
    }
    return map;
  }, [traces, palette]);

  // A list with a trace the dialog can open warms the dialog and waterfall chunks when the browser is idle, so the
  // first open is instant. Boards without such a list never load them.
  const openable = !embedded && traces.some((trace) => TRACE_ID.test(trace.traceId));
  useEffect(() => {
    if (!openable) return;
    const connection = typeof navigator === "undefined" ? undefined : (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
    return prefetchModuleWhenIdle(loadTraceDialog, connection);
  }, [openable]);

  useLayoutEffect(() => {
    const element = list.current;
    if (!element) return;
    let cancelled = false;
    const measure = () => {
      // Account for the hint's height so it cannot cause its own overflow.
      const availableHeight = element.clientHeight + (hintElement.current?.getBoundingClientRect().height ?? 0);
      const vertical = element.clientHeight > 0 && element.scrollHeight > availableHeight + 1;
      const horizontal = element.clientWidth > 0 && element.scrollWidth > element.clientWidth + 1;
      if (!cancelled) setOverflow(vertical && horizontal ? "both" : vertical ? "vertical" : horizontal ? "horizontal" : undefined);
    };
    measure();
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(measure);
    observer?.observe(element);
    if (element.firstElementChild) observer?.observe(element.firstElementChild);
    void document.fonts?.ready.then(measure);
    return () => { cancelled = true; observer?.disconnect(); };
  }, [traces, expandedTrace, traceView]);

  if (!traces.length && emptyState) return emptyState;
  const visibleTraces = traces.slice(0, MAX_ROWS);
  // Focus only sets the drilldown context. A trace row is the applied filter when the dashboard's variables hold its selection.
  const activate = onActivate ?? onContextChange;
  const focusTrace = (trace: Trace) => onContextChange?.(traceContext(trace));
  const canOpen = (trace: Trace) => !embedded && TRACE_ID.test(trace.traceId);
  const activateTrace = (trace: Trace) => {
    activate?.(traceContext(trace));
    if (canOpen(trace)) setExpandedTrace(trace.traceId);
  };
  // Search results carry no trace status, so the column is shown only when a row reports one.
  const reportsStatus = traces.some((trace) => statusReported(trace.status));
  const reportsHttp = traces.some(trace => trace.httpCodes?.length);
  const maximum = Math.max(
    1,
    ...visibleTraces.map((trace) =>
      Number.isFinite(trace.durationMs) ? Math.max(0, trace.durationMs) : 0,
    ),
  );
  const traceFieldColor = (trace: Trace) => {
    const status = trace.status.trim().toLowerCase();
    const failed = /^(error|fail|failed|failure|status_code_error)$/.test(status);
    const successful = /^(ok|success|succeeded|status_code_ok)$/.test(status);
    if (colorMode === "duration") {
      if (thresholds?.length && Number.isFinite(trace.durationMs)) {
        const matched = thresholdForValue(trace.durationMs, thresholds);
        const paint = thresholdPaint(matched);
        if (paint) return paint;
      }
      const ratio = Number.isFinite(trace.durationMs) ? trace.durationMs / maximum : 0;
      if (ratio >= 0.72) return thresholdPaint(thresholds?.find(t => t.status === "critical")) ?? "var(--gamma-status-critical, #b83b32)";
      if (ratio >= 0.38) return thresholdPaint(thresholds?.find(t => t.status === "warning")) ?? "var(--gamma-status-warning, #b57b1c)";
      return thresholdPaint(thresholds?.find(t => t.status === "ok")) ?? "var(--gamma-status-ok, #2e7d52)";
    }
    if (colorMode === "status") {
      if (failed) return thresholdPaint(thresholds?.find(t => t.status === "critical")) ?? "var(--gamma-status-critical, #b83b32)";
      if (successful) return thresholdPaint(thresholds?.find(t => t.status === "ok")) ?? "var(--gamma-status-ok, #2e7d52)";
      return thresholdPaint(thresholds?.find(t => t.status === "warning")) ?? "var(--gamma-status-warning, #b57b1c)";
    }
    return servicePalette.get(trace.service || "Unknown service") ?? seriesSlot(0, palette);
  };

  if (traceView === "waterfall" && visibleTraces.length > 0) {
    const activeTrace = visibleTraces.find(t => t.traceId === selectedInlineId) ?? visibleTraces[0];
    return (
      <div
        className={styles.traceListContainer}
        style={{ display: "flex", flexDirection: "column", height: "100%", minHeight: 0, gap: "6px" }}
        data-trace-view="waterfall"
        data-trace-color-mode={colorMode}
      >
        <div
          className="flex flex-none flex-wrap items-center gap-1.5 pb-1.5 border-b border-[var(--gamma-border)]"
          role="group"
          aria-label="Select trace waterfall"
        >
          {visibleTraces.slice(0, 6).map((trace) => {
            const selected = trace.traceId === activeTrace.traceId;
            const dotColor = traceFieldColor(trace);
            const traceIcon = resolveTraceIcon(trace, iconConfig);
            return (
              <button
                key={trace.traceId}
                type="button"
                aria-pressed={selected}
                onClick={() => {
                  setSelectedInlineId(trace.traceId);
                  onContextChange?.(traceContext(trace));
                }}
                className={`inline-flex items-center gap-1.5 rounded-[5px] border px-2 py-0.5 text-[11px] font-medium leading-tight transition-colors cursor-pointer ${
                  selected
                    ? "border-[var(--gamma-accent)] bg-[var(--gamma-accent-soft)] text-[var(--gamma-ink)]"
                    : "border-[var(--gamma-border)] bg-[var(--gamma-surface)] text-[var(--gamma-muted)] hover:text-[var(--gamma-ink)]"
                }`}
              >
                {traceIcon ? <TraceSpanIcon icon={traceIcon} size={12} /> : <span className="size-2 rounded-full flex-none" style={{ background: dotColor }} aria-hidden="true" />}
                <span className="max-w-[110px] truncate">{trace.service || trace.traceId.slice(0, 8)}</span>
                <span className="tabular-nums opacity-80">{formatMetric(trace.durationMs, "ms", false, widget.options?.decimals)}</span>
              </button>
            );
          })}
        </div>
        <div
          className="min-h-0 flex-1 overflow-auto flex flex-col"
          tabIndex={0}
          role="region"
          aria-label={`${widget.title} waterfall`}
        >
          <TraceWaterfall
            traceId={activeTrace.traceId}
            fallbackSpans={buildSyntheticSpans(activeTrace)}
            decimals={widget.options?.decimals}
            palette={palette}
            colorMode={colorMode}
            thresholds={thresholds}
            iconConfig={iconConfig}
            fitHeight
            widgetId={widget.id}
            hasDescription={Boolean(widget.description)}
          />
        </div>
      </div>
    );
  }

  return (
    <div className={styles.traceListContainer} data-trace-view="list" data-trace-color-mode={colorMode}>
    <div
      ref={list}
      className={styles.tableWrap}
      tabIndex={0}
      role="region"
      aria-label={`${widget.title} traces`}
      aria-describedby={overflow ? hintId : undefined}
    >
      <ChartTable className={styles.table} aria-label={widget.title}>
        <thead>
          <tr>
            <th scope="col">Service / operation</th>
            <th scope="col">Duration</th>
            {reportsHttp && <th scope="col">HTTP</th>}
            {reportsStatus && <th scope="col">Status</th>}
            <th scope="col" className={styles.numeric}>
              Started
            </th>
            {primaryDrilldown && <th scope="col" className={styles.numeric} aria-label="Drill down" />}
          </tr>
        </thead>
        <tbody>
          {visibleTraces.map((trace, index) => {
            const status = trace.status.trim().toLowerCase();
            const failed = /^(error|fail|failed|failure|status_code_error)$/.test(
              status,
            );
            const successful = /^(ok|success|succeeded|status_code_ok)$/.test(
              status,
            );
            const statusClass = failed
              ? styles.statusError
              : successful
                ? styles.statusSuccess
                : styles.statusNeutral;
            const fieldColor = traceFieldColor(trace);
            const serviceColor = servicePalette.get(trace.service || "Unknown service") ?? fieldColor;
            const traceIcon = resolveTraceIcon(trace, iconConfig);
            return (
              <Fragment key={`${trace.traceId}-${index}`}><tr
                tabIndex={activate || canOpen(trace) ? 0 : undefined}
                data-filter-active={
                  isApplied(traceContext(trace)) ? "" : undefined
                }
                aria-current={
                  isApplied(traceContext(trace)) ? "true" : undefined
                }
                className={
                  activate || canOpen(trace) ? contextStyles.interactiveRow : undefined
                }
                onFocus={(event) => {
                  if (onContextChange && !(event.target as HTMLElement).closest("[data-trace-waterfall-toggle]")) focusTrace(trace);
                }}
                onClick={(event) => {
                  // The waterfall toggle expands the trace and must not change filters. Portalled details are not part of the row.
                  const target = event.target as Element;
                  if (!event.currentTarget.contains(target) || target.closest("[data-trace-waterfall-toggle], [data-trace-detail], dialog")) return;
                  activateTrace(trace);
                }}
                onKeyDown={(event) => {
                  if (
                    (activate || canOpen(trace)) &&
                    event.target === event.currentTarget &&
                    (event.key === "Enter" || event.key === " ")
                  ) {
                    event.preventDefault();
                    activateTrace(trace);
                  }
                }}
              >
                <td>
                  <ObservationDetails
                    label={`Inspect trace ${trace.traceId}`}
                    enabled={!embedded && widget.options?.showTooltip !== false}
                    revision={trace}
                    details={
                      <>
                        <div className={configStyles.tooltipHeader}>
                          <strong className={configStyles.tooltipTitle}>
                            {trace.service || "Unknown service"}
                          </strong>
                          <span>{trace.operation || trace.traceId}</span>
                        </div>
                        <div className={configStyles.tooltipReading}>
                          <strong
                            data-metric-value={
                              Number.isFinite(trace.durationMs) &&
                              trace.durationMs >= 0
                                ? String(trace.durationMs)
                                : undefined
                            }
                          >
                            {Number.isFinite(trace.durationMs) &&
                            trace.durationMs >= 0
                              ? formatMetricDetails(trace.durationMs, "ms", widget.options?.decimals)
                              : NO_DATA}
                          </strong>
                          {statusReported(trace.status) && (
                            <span className={configStyles.tooltipStatus}>
                              {trace.status}
                            </span>
                          )}
                        </div>
                        <div className={configStyles.tooltipLabels}>
                          <dl>
                            <div>
                              <dt>Trace ID</dt>
                              <dd>{trace.traceId}</dd>
                            </div>
                            <div>
                              <dt>Service</dt>
                              <dd>{trace.service || "Unknown"}</dd>
                            </div>
                            <div>
                              <dt>Operation</dt>
                              <dd>{trace.operation || "Unknown"}</dd>
                            </div>
                          </dl>
                        </div>
                        <div className={configStyles.tooltipFooter}>
                          <span>Started</span>
                          {validTimestamp(trace.startTime) ? (
                            <time
                              dateTime={new Date(trace.startTime).toISOString()}
                            >
                              {fullDateTimeFormat.format(
                                new Date(trace.startTime),
                              )}
                            </time>
                          ) : (
                            "No valid timestamp"
                          )}
                        </div>
                        {!embedded && !!widget.drilldowns?.length && (
                          <ObservationDrilldowns widget={widget as Widget} context={traceContext(trace)} />
                        )}
                      </>
                    }
                  >
                    <span className="inline-flex items-center gap-1.5 min-w-0">
                      {traceIcon ? <TraceSpanIcon icon={traceIcon} size={13} /> : (
                        <span className="size-2 rounded-full flex-none" style={{ background: colorMode === "service" ? serviceColor : fieldColor }} aria-hidden="true" />
                      )}
                      <span className="min-w-0 truncate">
                        <span style={colorMode === "service" ? { color: serviceColor, fontWeight: 600 } : undefined}>
                          {trace.service || "Unknown service"}
                        </span>
                        <span className={styles.operation}>
                          {trace.operation || trace.traceId}
                        </span>
                      </span>
                    </span>
                  </ObservationDetails>
                  {canOpen(trace) && <button type="button" data-trace-waterfall-toggle className={styles.traceExpand} aria-expanded={expandedTrace === trace.traceId} onClick={event => { event.stopPropagation(); setExpandedTrace(previous => previous === trace.traceId ? undefined : trace.traceId); }}>
                    {expandedTrace === trace.traceId ? "Close waterfall" : "Waterfall"}
                  </button>}
                  {!embedded && expandedTrace === trace.traceId && (
                    <div data-trace-detail>
                    <LazyPanelBoundary label="Trace detail" onClose={() => setExpandedTrace(undefined)}>
                      <Suspense fallback={null}>
                        <TraceDialog
                          trace={trace}
                          traceId={trace.traceId}
                          decimals={widget.options?.decimals}
                          palette={palette}
                          colorMode={colorMode}
                          thresholds={thresholds}
                          iconConfig={iconConfig}
                          onClose={() => setExpandedTrace(undefined)}
                        />
                      </Suspense>
                    </LazyPanelBoundary>
                    </div>
                  )}
                </td>
                <td>
                  <div className={styles.traceTime}>
                    <span style={colorMode === "duration" ? { color: fieldColor, fontWeight: 600 } : undefined}>
                      {formatMetric(
                        trace.durationMs >= 0 ? trace.durationMs : NaN,
                        "ms",
                        false,
                        widget.options?.decimals,
                      )}
                    </span>
                    <span
                      className={styles.traceBar}
                      style={{
                        width: `${Number.isFinite(trace.durationMs) ? Math.max(4, (trace.durationMs / maximum) * 100) : 0}%`,
                        background: fieldColor,
                      }}
                    />
                  </div>
                </td>
                {reportsHttp && <td>{trace.httpCodes?.join(", ") || "—"}</td>}
                {reportsStatus && (
                  <td>
                    <span
                      className={`${styles.status} ${statusClass}`}
                      style={
                        colorMode === "status"
                          ? { borderColor: fieldColor, color: fieldColor }
                          : undefined
                      }
                    >
                      {trace.status || "Unknown"}
                    </span>
                  </td>
                )}
                <td className={styles.numeric}>
                  {validTimestamp(trace.startTime) ? (
                    <time
                      dateTime={new Date(trace.startTime).toISOString()}
                      title={fullDateTimeFormat.format(
                        new Date(trace.startTime),
                      )}
                    >
                      {timeFormat.format(new Date(trace.startTime))}
                    </time>
                  ) : (
                    "—"
                  )}
                </td>
                {primaryDrilldown && (
                  <td className={styles.numeric}>
                    <button
                      type="button"
                      className={configStyles.tableDrilldownBtn}
                      title={`${primaryDrilldown.title} (${trace.service || trace.traceId})`}
                      aria-label={`${primaryDrilldown.title} for ${trace.service || trace.traceId}`}
                      onClick={(event) => {
                        event.stopPropagation();
                        openDrilldown?.(primaryDrilldown, traceContext(trace));
                      }}
                    >
                      <ArrowUpRight size={13} aria-hidden="true" />
                    </button>
                  </td>
                )}
              </tr></Fragment>
            );
          })}
        </tbody>
      </ChartTable>
      {traces.length > MAX_ROWS && (
        <p className={styles.notice}>
          Showing {MAX_ROWS} of {traces.length} traces. Narrow the query to see
          others.
        </p>
      )}
    </div>
    {!reportsStatus && (
      <p className={styles.traceScrollHint} data-trace-status="hidden">
        {fetchTrace ? "Status is shown in the waterfall" : "Open Waterfall to inspect spans and status"}
      </p>
    )}
    {overflow && <p ref={hintElement} id={hintId} className={styles.traceScrollHint}>
      {overflow === "both" ? "Scroll to see all traces and columns" : overflow === "vertical" ? "Scroll to see all traces" : "Scroll horizontally to see more columns"}
    </p>}
    </div>
  );
}
