"use client";

import { useEffect, useId, useMemo, useRef, useState } from "react";
import { EmptyState } from "../chart-renderers";
import { useDashboardTimeZone } from "../dashboard-time-zone";
import { useDashboardWindow } from "../dashboard-window";
import type { DrilldownContext } from "../drilldown";
import { formatTimeTick } from "../chart-data";
import { truncationNote } from "../truncation";
import type { WidgetRendererProps } from "../widget-registry";
import {
  formatMemoryMiB,
  formatRatioPercent,
  MEMORY_REQUEST_LIMIT_NOTICE,
  MEMORY_REQUEST_LIMIT_SHORT_NOTICE,
  memoryRequestLedger,
  sortMemoryLedgerRows,
  type MemoryLedgerSort,
  type MemoryRequestLedgerRow,
} from "./memory-request-ledger-data";
import "../lazy-style-boundary.css?memory-request-ledger";
import styles from "./memory-request-ledger.module.css";

const SORT_OPTIONS: { value: MemoryLedgerSort; label: string }[] = [
  { value: "ratio_desc", label: "Memory used/request ↓" },
  { value: "used_desc", label: "Used MiB ↓" },
  { value: "request_desc", label: "Request MiB ↓" },
  { value: "pod_asc", label: "Pod identity A–Z" },
];

const HISTORY_WIDTH = 520;
const HISTORY_HEIGHT = 150;
const PLOT_LEFT = 54;
const PLOT_RIGHT = 14;
const PLOT_TOP = 16;
const PLOT_BOTTOM = 24;

function formatUtcClock(ms: number | null, timeZone: string, spanMs = 3600_000): string {
  if (ms === null) return "Unavailable";
  return formatTimeTick(ms, spanMs, timeZone);
}

interface PodHistoryChartProps {
  row: MemoryRequestLedgerRow;
  rangeStartMs: number | null;
  rangeEndMs: number | null;
  timeZone: string;
}

function PodHistoryChart({ row, rangeStartMs, rangeEndMs, timeZone }: PodHistoryChartProps) {
  const hatchId = useId();
  const points = row.history;

  const t0 = rangeStartMs ?? points[0]?.timestamp ?? 0;
  const t1 = rangeEndMs ?? points[points.length - 1]?.timestamp ?? t0;
  const spanMs = t1 > t0 ? t1 - t0 : 1;

  const maxDataMiB = Math.max(
    1,
    row.requestMiB ?? 0,
    row.usedMiB ?? 0,
    ...points.map(p => Math.max(p.usedMiB ?? 0, p.requestMiB ?? 0)),
  );
  const yCeiling = Math.ceil((maxDataMiB * 1.15) / 100) * 100;
  const plotW = HISTORY_WIDTH - PLOT_LEFT - PLOT_RIGHT;
  const plotH = HISTORY_HEIGHT - PLOT_TOP - PLOT_BOTTOM;

  const xOf = (ts: number) => PLOT_LEFT + Math.max(0, Math.min(1, (ts - t0) / spanMs)) * plotW;
  const yOf = (mib: number) => PLOT_TOP + plotH - Math.max(0, Math.min(1, mib / yCeiling)) * plotH;

  // Split into contiguous valid segments so missing samples/gaps never interpolate across unobserved time.
  const segments: { timestamp: number; value: number }[][] = [];
  let current: { timestamp: number; value: number }[] | null = null;
  const stepMs = points.length >= 2 ? (t1 - t0) / Math.max(1, points.length - 1) : 0;
  let prevTs: number | null = null;
  for (const pt of points) {
    if (pt.usedMiB === null) {
      current = null;
      prevTs = null;
      continue;
    }
    if (prevTs !== null && stepMs > 0 && pt.timestamp - prevTs > stepMs * 2.5) {
      current = null;
    }
    if (!current) {
      current = [];
      segments.push(current);
    }
    current.push({ timestamp: pt.timestamp, value: pt.usedMiB });
    prevTs = pt.timestamp;
  }

  const yTicks = [0, Math.round(yCeiling * 0.25), Math.round(yCeiling * 0.5), Math.round(yCeiling * 0.75), yCeiling];
  const xTicks = t1 > t0 ? [t0, t0 + spanMs * 0.5, t1] : [t0];
  const lastValid = segments.length ? segments[segments.length - 1][segments[segments.length - 1].length - 1] : null;
  const rangeLabel = t1 > t0 ? `${formatUtcClock(t0, timeZone)} – ${formatUtcClock(t1, timeZone)}` : formatUtcClock(t0, timeZone);

  return (
    <div className={styles.historyCard} data-memory-history={row.id}>
      <div className={styles.cardHeader}>
        <div>
          <h4 className={styles.cardTitle}>Selected pod memory history</h4>
          <span className={styles.cardSubtitle}>{rangeLabel}</span>
        </div>
        <div className={styles.historyLegend}>
          <span className={styles.legendSwatch}>
            <span className={styles.legendSolid} aria-hidden="true" />
            Used (MiB)
          </span>
          {row.requestMiB !== null && (
            <span className={styles.legendSwatch}>
              <span className={styles.legendDashed} aria-hidden="true" />
              Request ({formatMemoryMiB(row.requestMiB, "Not set")} MiB)
            </span>
          )}
        </div>
      </div>

      {points.length === 0 ? (
        <div className={styles.cardSubtitle}>No historical samples returned for {row.pod}.</div>
      ) : (
        <svg
          className={styles.historySvg}
          viewBox={`0 0 ${HISTORY_WIDTH} ${HISTORY_HEIGHT}`}
          role="img"
          aria-label={`Memory usage history for ${row.pod} from ${rangeLabel}. Latest used ${row.usedMiB !== null ? `${formatMemoryMiB(row.usedMiB, "No sample")} MiB` : "unavailable"}, request ${row.requestMiB !== null ? `${formatMemoryMiB(row.requestMiB, "Not set")} MiB` : "absent"}.`}
        >
          <defs>
            <pattern id={hatchId} width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
              <line x1="0" y1="0" x2="0" y2="8" stroke="var(--gamma-border)" strokeWidth="1.5" />
            </pattern>
          </defs>

          {yTicks.map(tick => {
            const y = yOf(tick);
            return (
              <g key={tick}>
                <line x1={PLOT_LEFT} x2={PLOT_LEFT + plotW} y1={y} y2={y} stroke="var(--gamma-border)" strokeOpacity="0.6" strokeWidth="1" />
                <text x={PLOT_LEFT - 6} y={y + 3.5} textAnchor="end" fontSize="10" fill="var(--gamma-muted)">
                  {tick} MiB
                </text>
              </g>
            );
          })}

          {row.gaps.map(gap => {
            const gx0 = xOf(gap.startMs);
            const gx1 = Math.max(gx0 + 4, xOf(gap.endMs));
            return (
              <g key={`${gap.startMs}-${gap.endMs}`} data-history-gap={`${gap.startMs}-${gap.endMs}`}>
                <rect x={gx0} y={PLOT_TOP} width={gx1 - gx0} height={plotH} fill={`url(#${hatchId})`} stroke="var(--gamma-border)" strokeDasharray="3 3" />
                <text x={(gx0 + gx1) / 2} y={PLOT_TOP + 16} textAnchor="middle" fontSize="9.5" fill="var(--gamma-muted)">
                  No samples
                </text>
              </g>
            );
          })}

          {row.requestMiB !== null && (
            <line
              x1={PLOT_LEFT}
              x2={PLOT_LEFT + plotW}
              y1={yOf(row.requestMiB)}
              y2={yOf(row.requestMiB)}
              stroke="var(--gamma-ink)"
              strokeWidth="1.4"
              strokeDasharray="4 4"
              data-request-reference={row.requestMiB}
            />
          )}

          {segments.map(seg => {
            const d = seg.map((pt, i) => `${i === 0 ? "M" : "L"}${xOf(pt.timestamp).toFixed(1)} ${yOf(pt.value).toFixed(1)}`).join(" ");
            return (
              <path
                key={seg[0].timestamp}
                d={d}
                fill="none"
                stroke="var(--gamma-chart-1)"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            );
          })}

          {lastValid && (
            <circle
              cx={xOf(lastValid.timestamp)}
              cy={yOf(lastValid.value)}
              r="3.5"
              fill="var(--gamma-chart-1)"
              stroke="var(--gamma-surface)"
              strokeWidth="1.5"
            />
          )}

          {xTicks.map((ts, idx) => (
            <text
              key={`${ts}-${idx}`}
              x={xOf(ts)}
              y={HISTORY_HEIGHT - 6}
              textAnchor={idx === 0 ? "start" : idx === xTicks.length - 1 ? "end" : "middle"}
              fontSize="10"
              fill="var(--gamma-muted)"
            >
              {formatUtcClock(ts, timeZone)}
            </text>
          ))}
        </svg>
      )}
    </div>
  );
}

/**
 * Pod-grain memory request comparison ledger (Study 07 / #261).
 * Keeps full pod identity visible, uses one linear zero-baseline shared scale with a consistent 100% reference line,
 * distinguishes observed zero / request absent / zero request / usage unavailable, renders statuses as non-interactive text,
 * and exposes keyboard-accessible selected-pod history and exact inspection.
 */
export function MemoryRequestLedger({ widget, result, embedded, onActivate, onContextChange }: WidgetRendererProps) {
  const { model } = useMemo(
    () => memoryRequestLedger(result, widget.config, widget.unit),
    [result, widget.config, widget.unit],
  );
  const timeZone = useDashboardTimeZone();
  const dashboardWindow = useDashboardWindow();
  const sortSelectId = useId();
  const [sort, setSort] = useState<MemoryLedgerSort>("ratio_desc");
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const rowButtons = useRef(new Map<string, HTMLButtonElement | null>());
  const interactive = !embedded;

  const validSorted = useMemo(() => sortMemoryLedgerRows(model.validRows, sort), [model.validRows, sort]);
  const unavailableSorted = useMemo(() => sortMemoryLedgerRows(model.unavailableRows, sort), [model.unavailableRows, sort]);

  // Reconcile selection against current rows: if selected pod vanished on refresh, fall back cleanly to null.
  const activeSelectedId = selectedId && model.rows.some(r => r.id === selectedId) ? selectedId : null;
  const selectedRow = useMemo(
    () => (activeSelectedId ? model.rows.find(r => r.id === activeSelectedId) ?? null : null),
    [activeSelectedId, model.rows],
  );

  // Escape dismisses inspection and returns focus to the triggering pod action button.
  useEffect(() => {
    if (!interactive || !activeSelectedId) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      const returnTarget = rowButtons.current.get(activeSelectedId);
      setSelectedId(null);
      returnTarget?.focus();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [interactive, activeSelectedId]);

  if (!model.rows.length) return <EmptyState />;

  const rangeStartMs = dashboardWindow?.rangeStart ?? model.rangeStartMs;
  const rangeEndMs = dashboardWindow?.rangeEnd ?? model.rangeEndMs;

  const makeContext = (row: MemoryRequestLedgerRow): DrilldownContext => ({
    series: row.pod,
    labels: {
      pod: row.pod,
      ...(row.namespace ? { namespace: row.namespace } : {}),
      ...(row.node ? { node: row.node } : {}),
    },
    value: row.usedMiB,
  });

  const handleSelectPod = (row: MemoryRequestLedgerRow) => {
    if (!interactive) return;
    const next = activeSelectedId === row.id ? null : row.id;
    setSelectedId(next);
    if (next) {
      onContextChange?.(makeContext(row));
    }
  };

  const handleClearSelection = () => {
    const returnTarget = activeSelectedId ? rowButtons.current.get(activeSelectedId) : null;
    setSelectedId(null);
    returnTarget?.focus();
  };

  const renderRow = (row: MemoryRequestLedgerRow) => {
    const isSelected = activeSelectedId === row.id;
    const hasRatio = row.ratioPercent !== null;
    const barWidthPercent = hasRatio ? Math.min(100, (row.ratioPercent! / model.scaleMaxPercent) * 100) : 0;

    return (
      <tr
        key={row.id}
        className={styles.dataRow}
        data-pod-row={row.pod}
        data-pod-state={row.state}
        data-selected={isSelected ? "true" : "false"}
      >
        <td className={styles.podCell}>
          {interactive ? (
            <button
              ref={el => {
                if (el) rowButtons.current.set(row.id, el);
                else rowButtons.current.delete(row.id);
              }}
              type="button"
              className={styles.podButton}
              aria-pressed={isSelected}
              aria-label={`Inspect ${row.pod}: used ${row.usedMiB !== null ? `${formatMemoryMiB(row.usedMiB, "No sample")} MiB` : "unavailable"}, request ${row.requestMiB !== null ? `${formatMemoryMiB(row.requestMiB, "Not set")} MiB` : "absent"}, ${row.stateLabel}`}
              onClick={() => handleSelectPod(row)}
            >
              <span className={styles.podName}>{row.pod}</span>
              {row.namespace && <span className={styles.podNs}>{row.namespace}</span>}
            </button>
          ) : (
            <div className={styles.podButton}>
              <span className={styles.podName}>{row.pod}</span>
              {row.namespace && <span className={styles.podNs}>{row.namespace}</span>}
            </div>
          )}
        </td>

        <td className={styles.numCell} data-col-label="Used MiB">
          <span className={row.usedMiB === null ? styles.mutedValue : undefined}>
            {formatMemoryMiB(row.usedMiB, "No sample")}
          </span>
        </td>

        <td className={styles.numCell} data-col-label="Request MiB">
          <span className={row.requestMiB === null ? styles.mutedValue : undefined}>
            {formatMemoryMiB(row.requestMiB, "Not set")}
          </span>
        </td>

        <td className={styles.ratioCell} data-col-label="Used/request (%)">
          {hasRatio ? (
            <div className={styles.ratioLine}>
              <div
                className={styles.track}
                data-scale-max={model.scaleMaxPercent}
                data-reference-pct={model.referencePositionPercent.toFixed(2)}
                aria-hidden="true"
              >
                <span
                  className={styles.bar}
                  data-state={row.state}
                  data-observed-zero={row.state === "observed_zero" ? "true" : undefined}
                  data-width-pct={barWidthPercent.toFixed(2)}
                  style={row.state === "observed_zero" ? undefined : { width: `${barWidthPercent.toFixed(2)}%` }}
                />
                <span
                  className={styles.referenceLine}
                  data-reference-line="100%"
                  style={{ left: `${model.referencePositionPercent.toFixed(2)}%` }}
                />
              </div>
              <span className={styles.ratioValue} data-ratio-value={row.pod}>
                {formatRatioPercent(row.ratioPercent)}
              </span>
            </div>
          ) : (
            <span className={styles.ratioUnavailableDash} data-ratio-value={row.pod} aria-label="Ratio unavailable">
              —
            </span>
          )}
        </td>

        <td className={styles.stateCell} data-col-label="State">
          <span className={styles.stateText} data-state={row.state}>
            {row.stateLabel}
          </span>
        </td>
      </tr>
    );
  };

  return (
    <div className={styles.ledger} data-kubernetes="memory-request-ledger">
      <div className={styles.summaryBar}>
        <div className={styles.summaryStats}>
          <span>{model.totalPods} {model.totalPods === 1 ? "pod" : "pods"}</span>
          <span className={styles.summaryDot} aria-hidden="true">·</span>
          <span>{model.aboveRequestCount} above request</span>
          <span className={styles.summaryDot} aria-hidden="true">·</span>
          <span>{model.unavailableRatioCount} {model.unavailableRatioCount === 1 ? "ratio" : "ratios"} unavailable</span>
        </div>

        <div className={styles.summaryControls}>
          {interactive && (
            <label className={styles.sortLabel} htmlFor={sortSelectId}>
              Sort
              <select
                id={sortSelectId}
                className={styles.sortSelect}
                aria-label="Sort pods"
                value={sort}
                onChange={e => setSort(e.target.value as MemoryLedgerSort)}
              >
                {SORT_OPTIONS.map(opt => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
            </label>
          )}
          <span className={styles.limitBadge}>{MEMORY_REQUEST_LIMIT_SHORT_NOTICE}</span>
        </div>
      </div>

      <div className={styles.tableWrap}>
        <table className={styles.table} aria-label="Pod memory used versus request comparison">
          <thead>
            <tr>
              <th scope="col">Pod</th>
              <th scope="col" className={styles.numCol}>Used MiB</th>
              <th scope="col" className={styles.numCol}>Request MiB</th>
              <th scope="col">
                <div className={styles.scaleHead}>
                  <span>Used/request (%)</span>
                  <div className={styles.scaleAxis} aria-hidden="true">
                    {model.ticks.map(tick => {
                      const pct = (tick / model.scaleMaxPercent) * 100;
                      const align = tick === 0 ? "start" : tick === model.scaleMaxPercent ? "end" : "center";
                      return (
                        <span
                          key={tick}
                          className={styles.scaleTick}
                          data-align={align}
                          style={{ left: `${pct.toFixed(2)}%` }}
                        >
                          {tick}%
                        </span>
                      );
                    })}
                  </div>
                </div>
              </th>
              <th scope="col" className={styles.stateCol}>State</th>
            </tr>
          </thead>
          <tbody>
            {validSorted.map(renderRow)}
            {unavailableSorted.length > 0 && (
              <tr className={styles.groupRow}>
                <td colSpan={5}>Ratios unavailable</td>
              </tr>
            )}
            {unavailableSorted.map(renderRow)}
          </tbody>
        </table>
      </div>

      {selectedRow && (
        <div
          className={styles.detailDeck}
          role="region"
          aria-label={`Selected pod inspection: ${selectedRow.pod}`}
          data-selected-pod-inspector={selectedRow.id}
        >
          <PodHistoryChart
            row={selectedRow}
            rangeStartMs={rangeStartMs}
            rangeEndMs={rangeEndMs}
            timeZone={timeZone}
          />
          <div className={styles.inspectorCard}>
            <div className={styles.cardHeader}>
              <h4 className={styles.cardTitle}>Selected pod</h4>
              <span className={styles.stateText} data-state={selectedRow.state}>
                {selectedRow.stateLabel}
              </span>
            </div>
            <dl className={styles.inspectorList}>
              <dt>Pod</dt>
              <dd>{selectedRow.pod}</dd>
              <dt>Namespace</dt>
              <dd>{selectedRow.namespace ?? "not supplied"}</dd>
              {selectedRow.node && (
                <>
                  <dt>Node</dt>
                  <dd>{selectedRow.node}</dd>
                </>
              )}
              <dt>Last observation</dt>
              <dd>{formatUtcClock(selectedRow.lastObservedMs, timeZone)}</dd>
              <dt>Used</dt>
              <dd>{selectedRow.usedMiB !== null ? `${formatMemoryMiB(selectedRow.usedMiB, "No sample")} MiB` : "No sample"}</dd>
              <dt>Request</dt>
              <dd>{selectedRow.requestMiB !== null ? `${formatMemoryMiB(selectedRow.requestMiB, "Not set")} MiB` : "Not set"}</dd>
              <dt>Used/request</dt>
              <dd>{formatRatioPercent(selectedRow.ratioPercent)}</dd>
              <dt>Memory limit</dt>
              <dd>{selectedRow.limitMiB !== null ? `${formatMemoryMiB(selectedRow.limitMiB, "not supplied")} MiB` : "not supplied"}</dd>
            </dl>
            <div className={styles.inspectorActions}>
              {interactive && onActivate && (
                <button
                  type="button"
                  className={`${styles.actionButton} ${styles.primaryAction}`}
                  onClick={() => onActivate(makeContext(selectedRow))}
                >
                  Open pod
                </button>
              )}
              {interactive && (
                <button
                  type="button"
                  className={styles.actionButton}
                  onClick={handleClearSelection}
                >
                  Clear selection
                </button>
              )}
            </div>
          </div>
        </div>
      )}

      <div className={styles.footerNote}>
        <span>{MEMORY_REQUEST_LIMIT_NOTICE}</span>
        {model.excludedAggregates > 0 && (
          <span className={styles.aggregateNotice}>
            {model.excludedAggregates} non-pod aggregate {model.excludedAggregates === 1 ? "series" : "series"} excluded (pod-grain only).
          </span>
        )}
        {truncationNote(result) && <span>{truncationNote(result)}</span>}
      </div>
    </div>
  );
}
