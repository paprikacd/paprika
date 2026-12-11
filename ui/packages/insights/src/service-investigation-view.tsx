"use client";

import {
  useCallback,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
} from "react";
import { Pause, Play, RefreshCw } from "lucide-react";
import { GammaButton } from "./gamma/button";
import { useOwnedTransition } from "./motion-ownership";
import {
  SERVICE_INVESTIGATION_MOBILE_ORDER,
  buildServiceInvestigationModel,
  formatErrorRatioPct,
  formatInvestigationTime,
  formatInvestigationTimeLabel,
  formatLatencyMs,
  formatThroughputCompact,
  formatThroughputExact,
  type InvestigationReading,
  type PlotSegmentPoint,
  type ServiceInvestigationInput,
  type ServiceInvestigationModel,
  type ServiceInvestigationTrace,
} from "./service-investigation-data";
import styles from "./service-investigation-view.module.css";

const VIEW_WIDTH = 760;
const PLOT_LEFT = 56;
const PLOT_RIGHT = 740;
const PLOT_WIDTH = PLOT_RIGHT - PLOT_LEFT;

const PRIMARY_HEIGHT = 216;
const PRIMARY_TOP = 26;
const PRIMARY_BOTTOM = 186;

const TRACK_HEIGHT = 112;
const TRACK_TOP = 14;
const TRACK_BOTTOM = 86;

export interface ServiceInvestigationViewProps {
  input: ServiceInvestigationInput;
  /** Controlled theme token scope ("light" | "dark") so Light/Dark comparisons preserve identical content. */
  theme?: "light" | "dark";
  /** Controlled session reading pause (optional; falls back to local session-only state). */
  paused?: boolean;
  frozenAtMs?: number | null;
  onTogglePause?: (nextPaused: boolean) => void;
  onRefresh?: () => void;
  onSelectTrace?: (trace: ServiceInvestigationTrace, scope: { service: string; environment: string; rangeStartMs: number; rangeEndMs: number }) => void;
  /** Optional initial state for the exact-data table. */
  defaultShowExactData?: boolean;
}

function mapX(timestampMs: number, rangeStartMs: number, rangeEndMs: number): number {
  const span = Math.max(1, rangeEndMs - rangeStartMs);
  const clamped = Math.max(rangeStartMs, Math.min(rangeEndMs, timestampMs));
  return PLOT_LEFT + ((clamped - rangeStartMs) / span) * PLOT_WIDTH;
}

function mapY(value: number, maxValue: number, top: number, bottom: number): number {
  const safeMax = Math.max(1e-6, maxValue);
  const ratio = Math.max(0, Math.min(1, value / safeMax));
  return bottom - ratio * (bottom - top);
}

function segmentsToPath(
  segments: readonly PlotSegmentPoint[][],
  rangeStartMs: number,
  rangeEndMs: number,
  maxValue: number,
  top: number,
  bottom: number,
): string[] {
  return segments
    .filter((segment) => segment.length > 0)
    .map((segment) =>
      segment
        .map((pt, index) => {
          const x = mapX(pt.timestampMs, rangeStartMs, rangeEndMs).toFixed(2);
          const y = mapY(pt.value, maxValue, top, bottom).toFixed(2);
          return `${index === 0 ? "M" : "L"}${x},${y}`;
        })
        .join(" "),
    );
}

function buildTimeTicks(rangeStartMs: number, rangeEndMs: number, count = 7): number[] {
  if (rangeEndMs <= rangeStartMs) return [rangeStartMs];
  const ticks: number[] = [];
  const step = (rangeEndMs - rangeStartMs) / Math.max(1, count - 1);
  for (let i = 0; i < count; i += 1) {
    ticks.push(Math.round(rangeStartMs + i * step));
  }
  return ticks;
}

function formatMissingIntervalSummary(model: ServiceInvestigationModel): string | null {
  const { missingCount, missingIntervals } = model.metricCoverage;
  if (missingCount === 0 || missingIntervals.length === 0) return null;
  const ranges = missingIntervals
    .map((gap) => {
      const start = formatInvestigationTime(gap.startMs, model.timeZone);
      const end = formatInvestigationTime(gap.endMs, model.timeZone);
      return start === end ? start : `${start}–${end}`;
    })
    .join(", ");
  return `${missingCount} missing ${missingCount === 1 ? "sample" : "samples"} · ${ranges}`;
}

export function ServiceInvestigationView({
  input,
  theme = "light",
  paused: controlledPaused,
  frozenAtMs: controlledFrozenAtMs,
  onTogglePause,
  onRefresh,
  onSelectTrace,
  defaultShowExactData = false,
}: ServiceInvestigationViewProps) {
  const hatchId = useId().replace(/:/g, "");
  const model = useMemo(() => buildServiceInvestigationModel(input), [input]);
  const primaryPlotRef = useRef<SVGSVGElement | null>(null);

  const [localPaused, setLocalPaused] = useState(false);
  const [localFrozenAtMs, setLocalFrozenAtMs] = useState<number | null>(null);
  const isPaused = controlledPaused ?? localPaused;
  const frozenAtMs = controlledFrozenAtMs ?? (isPaused ? localFrozenAtMs ?? model.latest?.timestampMs ?? model.rangeEndMs : null);

  const [selectedTimestampMs, setSelectedTimestampMs] = useState<number | null>(
    () => input.initialSelectedTimestampMs ?? null,
  );
  const [hoveredTimestampMs, setHoveredTimestampMs] = useState<number | null>(null);
  const [showExactData, setShowExactData] = useState(defaultShowExactData);

  // Reconcile selection against the authoritative range without cascading effects:
  // if the previously pinned timestamp falls outside the refreshed range, treat it as cleared
  // and display an explicit reconciliation notice rather than showing stale numbers.
  const selectedOutOfRange =
    selectedTimestampMs !== null &&
    (selectedTimestampMs < model.rangeStartMs || selectedTimestampMs > model.rangeEndMs);
  const effectiveSelectedTimestampMs = selectedOutOfRange ? null : selectedTimestampMs;
  const selectionNotice = selectedOutOfRange ? "Selection cleared after refresh" : null;

  const inspectorTransition = useOwnedTransition(effectiveSelectedTimestampMs !== null, {
    durationMs: 160,
  });

  const handleTogglePause = useCallback(() => {
    const next = !isPaused;
    if (onTogglePause) {
      onTogglePause(next);
    } else {
      setLocalPaused(next);
      setLocalFrozenAtMs(next ? model.latest?.timestampMs ?? model.rangeEndMs : null);
    }
  }, [isPaused, onTogglePause, model.latest, model.rangeEndMs]);

  const selectedIndex = useMemo(() => {
    if (effectiveSelectedTimestampMs === null) return -1;
    return model.grid.findIndex((row) => row.timestampMs === effectiveSelectedTimestampMs);
  }, [model.grid, effectiveSelectedTimestampMs]);

  const selectedReading: InvestigationReading | null =
    selectedIndex >= 0 ? model.grid[selectedIndex]! : null;

  const activeTimestampMs = hoveredTimestampMs ?? effectiveSelectedTimestampMs;
  const activeReading = useMemo(() => {
    if (activeTimestampMs === null) return null;
    return model.grid.find((row) => row.timestampMs === activeTimestampMs) ?? null;
  }, [model.grid, activeTimestampMs]);

  const selectTimestamp = useCallback((timestampMs: number) => {
    setSelectedTimestampMs(timestampMs);
  }, []);

  const clearSelection = useCallback(() => {
    setSelectedTimestampMs(null);
    setHoveredTimestampMs(null);
    primaryPlotRef.current?.focus();
  }, []);

  const stepSelection = useCallback(
    (delta: number) => {
      if (model.grid.length === 0) return;
      const startIndex = selectedIndex >= 0 ? selectedIndex : model.grid.length - 1;
      const nextIndex = Math.max(0, Math.min(model.grid.length - 1, startIndex + delta));
      selectTimestamp(model.grid[nextIndex]!.timestampMs);
    },
    [model.grid, selectedIndex, selectTimestamp],
  );

  const findNearestTimestamp = useCallback(
    (clientX: number, svg: SVGSVGElement): number | null => {
      if (model.grid.length === 0) return null;
      const rect = svg.getBoundingClientRect();
      if (rect.width <= 0) return model.grid[0]!.timestampMs;
      const svgX = ((clientX - rect.left) / rect.width) * VIEW_WIDTH;
      const ratio = Math.max(0, Math.min(1, (svgX - PLOT_LEFT) / PLOT_WIDTH));
      const targetTs = model.rangeStartMs + ratio * (model.rangeEndMs - model.rangeStartMs);
      let best = model.grid[0]!;
      let bestDist = Math.abs(best.timestampMs - targetTs);
      for (const row of model.grid) {
        const dist = Math.abs(row.timestampMs - targetTs);
        if (dist < bestDist) {
          best = row;
          bestDist = dist;
        }
      }
      return best.timestampMs;
    },
    [model.grid, model.rangeStartMs, model.rangeEndMs],
  );

  const handlePlotMove = useCallback(
    (event: MouseEvent<SVGSVGElement>) => {
      const ts = findNearestTimestamp(event.clientX, event.currentTarget);
      if (ts !== null) setHoveredTimestampMs(ts);
    },
    [findNearestTimestamp],
  );

  const handlePlotClick = useCallback(
    (event: MouseEvent<SVGSVGElement>) => {
      const ts = findNearestTimestamp(event.clientX, event.currentTarget);
      if (ts !== null) selectTimestamp(ts);
    },
    [findNearestTimestamp, selectTimestamp],
  );

  const handlePlotKeyDown = useCallback(
    (event: KeyboardEvent<SVGSVGElement>) => {
      if (event.key === "ArrowLeft") {
        event.preventDefault();
        stepSelection(-1);
      } else if (event.key === "ArrowRight") {
        event.preventDefault();
        stepSelection(1);
      } else if (event.key === "Home" && model.grid.length > 0) {
        event.preventDefault();
        selectTimestamp(model.grid[0]!.timestampMs);
      } else if (event.key === "End" && model.grid.length > 0) {
        event.preventDefault();
        selectTimestamp(model.grid[model.grid.length - 1]!.timestampMs);
      } else if (event.key === "Enter" && effectiveSelectedTimestampMs === null && model.latest) {
        event.preventDefault();
        selectTimestamp(model.latest.timestampMs);
      } else if (event.key === "Escape") {
        event.preventDefault();
        clearSelection();
      }
    },
    [
      stepSelection,
      model.grid,
      model.latest,
      effectiveSelectedTimestampMs,
      selectTimestamp,
      clearSelection,
    ],
  );

  const handleInspectorKeyDown = useCallback(
    (event: KeyboardEvent<HTMLElement>) => {
      if (event.key === "Escape") {
        event.preventDefault();
        clearSelection();
      }
    },
    [clearSelection],
  );

  const timeTicks = useMemo(
    () => buildTimeTicks(model.rangeStartMs, model.rangeEndMs, 7),
    [model.rangeStartMs, model.rangeEndMs],
  );

  const latencyTicks = useMemo(() => {
    const step = model.domains.latencyMaxMs / 6;
    return Array.from({ length: 7 }, (_, i) => Math.round(i * step));
  }, [model.domains.latencyMaxMs]);

  const requestTicks = useMemo(() => {
    const step = model.domains.requestsMax / 4;
    return Array.from({ length: 5 }, (_, i) => Math.round(i * step));
  }, [model.domains.requestsMax]);

  const errorTicks = useMemo(() => {
    const step = model.domains.errorRatioMaxPct / 4;
    return Array.from({ length: 5 }, (_, i) => Number((i * step).toFixed(2)));
  }, [model.domains.errorRatioMaxPct]);

  const p50Paths = useMemo(
    () =>
      segmentsToPath(
        model.segments.p50,
        model.rangeStartMs,
        model.rangeEndMs,
        model.domains.latencyMaxMs,
        PRIMARY_TOP,
        PRIMARY_BOTTOM,
      ),
    [model.segments.p50, model.rangeStartMs, model.rangeEndMs, model.domains.latencyMaxMs],
  );
  const p95Paths = useMemo(
    () =>
      segmentsToPath(
        model.segments.p95,
        model.rangeStartMs,
        model.rangeEndMs,
        model.domains.latencyMaxMs,
        PRIMARY_TOP,
        PRIMARY_BOTTOM,
      ),
    [model.segments.p95, model.rangeStartMs, model.rangeEndMs, model.domains.latencyMaxMs],
  );
  const p99Paths = useMemo(
    () =>
      segmentsToPath(
        model.segments.p99,
        model.rangeStartMs,
        model.rangeEndMs,
        model.domains.latencyMaxMs,
        PRIMARY_TOP,
        PRIMARY_BOTTOM,
      ),
    [model.segments.p99, model.rangeStartMs, model.rangeEndMs, model.domains.latencyMaxMs],
  );
  const requestPaths = useMemo(
    () =>
      segmentsToPath(
        model.segments.requests,
        model.rangeStartMs,
        model.rangeEndMs,
        model.domains.requestsMax,
        TRACK_TOP,
        TRACK_BOTTOM,
      ),
    [model.segments.requests, model.rangeStartMs, model.rangeEndMs, model.domains.requestsMax],
  );
  const errorPaths = useMemo(
    () =>
      segmentsToPath(
        model.segments.errorRatio,
        model.rangeStartMs,
        model.rangeEndMs,
        model.domains.errorRatioMaxPct,
        TRACK_TOP,
        TRACK_BOTTOM,
      ),
    [model.segments.errorRatio, model.rangeStartMs, model.rangeEndMs, model.domains.errorRatioMaxPct],
  );

  const missingSummary = formatMissingIntervalSummary(model);
  const timeWindowLabel = `${formatInvestigationTime(model.rangeStartMs, model.timeZone)}–${formatInvestigationTimeLabel(model.rangeEndMs, model.timeZone)}`;
  const crosshairX =
    activeTimestampMs !== null
      ? mapX(activeTimestampMs, model.rangeStartMs, model.rangeEndMs)
      : null;

  const renderGapBands = (top: number, bottom: number) =>
    model.metricCoverage.missingIntervals.map((gap) => {
      const halfStep = model.stepMs * 0.5;
      const x1 = mapX(gap.startMs - halfStep, model.rangeStartMs, model.rangeEndMs);
      const x2 = mapX(gap.endMs + halfStep, model.rangeStartMs, model.rangeEndMs);
      return (
        <rect
          key={`gap-${gap.startMs}-${gap.endMs}`}
          data-testid="missing-sample-band"
          x={x1}
          y={top}
          width={Math.max(4, x2 - x1)}
          height={bottom - top}
          fill={`url(#${hatchId})`}
        />
      );
    });

  return (
    <section
      className={styles.workspace}
      data-gamma-theme={theme}
      data-status={model.status}
      data-mobile-order={SERVICE_INVESTIGATION_MOBILE_ORDER.join(",")}
      aria-label={`${model.title}: ${model.service}`}
    >
      {/* 1. Single consolidated top scope, freshness, and session reading-pause bar */}
      <header className={styles.scopeBar} data-region="scope-bar">
        <div className={styles.scopeIdentity}>
          <h2 className={styles.title}>{model.title}</h2>
          <div className={styles.scopeChips}>
            <span className={styles.scopeChip}>
              <span className={styles.scopeChipLabel}>Service</span>
              <strong>{model.service}</strong>
            </span>
            <span className={styles.scopeChip}>
              <span className={styles.scopeChipLabel}>Environment</span>
              <strong>{model.environment}</strong>
            </span>
            <span className={styles.scopeChip} data-testid="investigation-window">
              {timeWindowLabel}
            </span>
          </div>
        </div>
        <div className={styles.scopeControls}>
          {isPaused && frozenAtMs !== null && (
            <span className={styles.pausedBadge} data-testid="paused-indicator">
              Paused · {formatInvestigationTime(frozenAtMs, model.timeZone)}
            </span>
          )}
          <GammaButton
            size="sm"
            variant={isPaused ? "primary" : "quiet"}
            aria-pressed={isPaused}
            onClick={handleTogglePause}
          >
            {isPaused ? <Play size={13} aria-hidden="true" /> : <Pause size={13} aria-hidden="true" />}
            <span>{isPaused ? "Resume" : "Pause"}</span>
          </GammaButton>
          {onRefresh && (
            <GammaButton size="sm" variant="quiet" aria-label="Refresh investigation" onClick={onRefresh}>
              <RefreshCw size={13} aria-hidden="true" />
              <span>Refresh</span>
            </GammaButton>
          )}
        </div>
      </header>

      {model.status === "error" && (
        <div role="alert" className={`${styles.statusBanner} ${styles.statusBannerError}`}>
          {model.errorMessage ?? "Unable to load metric evidence for this scope."}
        </div>
      )}

      {model.status === "empty" && (
        <div role="status" className={styles.statusBanner}>
          No metric or trace observations were returned for {model.service} ({model.environment}) in{" "}
          {timeWindowLabel}.
        </div>
      )}

      <div className={styles.compositionGrid}>
        {/* 2. Compact Latest strip — strictly anchored to latest timestamp */}
        <section
          className={styles.latestStrip}
          data-region="latest-strip"
          aria-label="Latest service readings"
        >
          <div className={styles.latestHeading} data-testid="latest-timestamp">
            {model.latest
              ? `Latest · ${formatInvestigationTimeLabel(model.latest.timestampMs, model.timeZone)}`
              : "Latest · Unavailable"}
          </div>
          <div className={styles.latestMetrics}>
            <div className={styles.latestCell}>
              <span className={styles.latestLabel}>p95</span>
              <span className={styles.latestValue} data-testid="latest-p95">
                {formatLatencyMs(model.latest?.p95Ms ?? null)}
              </span>
            </div>
            <div className={styles.latestCell}>
              <span className={styles.latestLabel}>Requests</span>
              <span className={styles.latestValue} data-testid="latest-requests">
                {formatThroughputCompact(model.latest?.requestsPerSec ?? null)}
              </span>
            </div>
            <div className={styles.latestCell}>
              <span className={styles.latestLabel}>5xx</span>
              <span className={styles.latestValue} data-testid="latest-5xx">
                {formatErrorRatioPct(model.latest?.errorRatioPct ?? null)}
              </span>
            </div>
          </div>
          <div className={styles.coverageNote} data-testid="metric-coverage-label">
            {model.metricCoverage.label}
          </div>
        </section>

        {/* 3. Dominant primary latency percentiles plot (early at 390px) */}
        <section
          className={styles.primaryCard}
          data-region="latency-primary"
          aria-label="Latency percentiles"
        >
          <div className={styles.cardHeader}>
            <h3 className={styles.cardTitle}>Latency percentiles</h3>
            <div className={styles.legendRow} aria-label="Latency series legend">
              <span className={styles.legendItem}>
                <span
                  className={styles.legendSwatch}
                  style={{ borderTopStyle: "solid", borderTopColor: "var(--gamma-chart-1, #2563eb)" }}
                />
                <span>p50</span>
              </span>
              <span className={styles.legendItem}>
                <span
                  className={styles.legendSwatch}
                  style={{ borderTopStyle: "dashed", borderTopColor: "var(--gamma-chart-4, #7c3aed)" }}
                />
                <span>p95</span>
              </span>
              <span className={styles.legendItem}>
                <span
                  className={styles.legendSwatch}
                  style={{ borderTopStyle: "dotted", borderTopColor: "var(--gamma-chart-2, #ea580c)" }}
                />
                <span>p99</span>
              </span>
            </div>
          </div>

          {missingSummary && (
            <div className={styles.gapCaption} data-testid="missing-gap-summary">
              {missingSummary}
            </div>
          )}

          <div className={styles.plotWrap}>
            <svg
              ref={primaryPlotRef}
              className={styles.plotSvg}
              viewBox={`0 0 ${VIEW_WIDTH} ${PRIMARY_HEIGHT}`}
              role="group"
              tabIndex={0}
              aria-label={`Latency percentiles plot for ${model.service}, ${timeWindowLabel}. Use Left and Right arrow keys to step timestamps, Enter to pin, Escape to clear.`}
              onMouseMove={handlePlotMove}
              onMouseLeave={() => setHoveredTimestampMs(null)}
              onClick={handlePlotClick}
              onKeyDown={handlePlotKeyDown}
            >
              <defs>
                <pattern
                  id={hatchId}
                  width="6"
                  height="6"
                  patternUnits="userSpaceOnUse"
                  patternTransform="rotate(45)"
                >
                  <line
                    x1="0"
                    y1="0"
                    x2="0"
                    y2="6"
                    stroke="var(--gamma-border)"
                    strokeWidth="1.5"
                  />
                </pattern>
              </defs>

              {latencyTicks.map((tick) => {
                const y = mapY(tick, model.domains.latencyMaxMs, PRIMARY_TOP, PRIMARY_BOTTOM);
                return (
                  <g key={`lat-y-${tick}`}>
                    <line
                      x1={PLOT_LEFT}
                      y1={y}
                      x2={PLOT_RIGHT}
                      y2={y}
                      stroke="var(--gamma-border)"
                      strokeOpacity="0.45"
                    />
                    <text
                      x={PLOT_LEFT - 8}
                      y={y + 3}
                      textAnchor="end"
                      fontSize="10"
                      fill="var(--gamma-muted)"
                    >
                      {tick} ms
                    </text>
                  </g>
                );
              })}

              {renderGapBands(PRIMARY_TOP, PRIMARY_BOTTOM)}

              {/* Event annotations (e.g. Release v2.8.1) */}
              {model.annotations.map((ann) => {
                const x = mapX(ann.timestampMs, model.rangeStartMs, model.rangeEndMs);
                return (
                  <g key={ann.id} data-testid={`annotation-${ann.id}`}>
                    <line
                      x1={x}
                      y1={PRIMARY_TOP}
                      x2={x}
                      y2={PRIMARY_BOTTOM}
                      stroke="var(--gamma-muted)"
                      strokeDasharray="4 3"
                    />
                    <text
                      x={x}
                      y={PRIMARY_TOP - 8}
                      textAnchor="middle"
                      fontSize="10.5"
                      fontWeight="700"
                      fill="var(--gamma-ink)"
                    >
                      {ann.label}
                    </text>
                  </g>
                );
              })}

              {/* Segmented series strokes — zero strokes across missing buckets */}
              {p50Paths.map((d, idx) => (
                <path
                  key={`p50-${idx}`}
                  data-series="p50"
                  d={d}
                  fill="none"
                  stroke="var(--gamma-chart-1, #2563eb)"
                  strokeWidth="2"
                />
              ))}
              {p95Paths.map((d, idx) => (
                <path
                  key={`p95-${idx}`}
                  data-series="p95"
                  d={d}
                  fill="none"
                  stroke="var(--gamma-chart-4, #7c3aed)"
                  strokeWidth="2"
                  strokeDasharray="6 4"
                />
              ))}
              {p99Paths.map((d, idx) => (
                <path
                  key={`p99-${idx}`}
                  data-series="p99"
                  d={d}
                  fill="none"
                  stroke="var(--gamma-chart-2, #ea580c)"
                  strokeWidth="2"
                  strokeDasharray="3 3"
                />
              ))}

              {/* Synchronized crosshair + active point markers */}
              {crosshairX !== null && (
                <g data-testid="latency-crosshair">
                  <line
                    x1={crosshairX}
                    y1={PRIMARY_TOP - 4}
                    x2={crosshairX}
                    y2={PRIMARY_BOTTOM}
                    stroke="var(--gamma-ink)"
                    strokeWidth="1.25"
                  />
                  {activeReading?.p50Ms !== null && activeReading?.p50Ms !== undefined && (
                    <circle
                      cx={crosshairX}
                      cy={mapY(activeReading.p50Ms, model.domains.latencyMaxMs, PRIMARY_TOP, PRIMARY_BOTTOM)}
                      r="4"
                      fill="var(--gamma-chart-1, #2563eb)"
                    />
                  )}
                  {activeReading?.p95Ms !== null && activeReading?.p95Ms !== undefined && (
                    <circle
                      cx={crosshairX}
                      cy={mapY(activeReading.p95Ms, model.domains.latencyMaxMs, PRIMARY_TOP, PRIMARY_BOTTOM)}
                      r="4"
                      fill="var(--gamma-chart-4, #7c3aed)"
                    />
                  )}
                  {activeReading?.p99Ms !== null && activeReading?.p99Ms !== undefined && (
                    <circle
                      cx={crosshairX}
                      cy={mapY(activeReading.p99Ms, model.domains.latencyMaxMs, PRIMARY_TOP, PRIMARY_BOTTOM)}
                      r="4"
                      fill="var(--gamma-chart-2, #ea580c)"
                    />
                  )}
                </g>
              )}

              {/* Authoritative shared X axis */}
              {timeTicks.map((tick) => {
                const x = mapX(tick, model.rangeStartMs, model.rangeEndMs);
                return (
                  <text
                    key={`lat-x-${tick}`}
                    x={x}
                    y={PRIMARY_HEIGHT - 8}
                    textAnchor="middle"
                    fontSize="10"
                    fill="var(--gamma-muted)"
                  >
                    {formatInvestigationTime(tick, model.timeZone)}
                  </text>
                );
              })}
            </svg>
          </div>
        </section>

        {/* 4. Single docked persistent inspector (desktop rail; immediately below latency plot at 390px) */}
        <aside
          role="region"
          aria-label="Selected observation inspector"
          className={styles.inspectorCard}
          data-region="selected-inspector"
          data-transition-phase={inspectorTransition.phase}
          onKeyDown={handleInspectorKeyDown}
        >
          {selectedReading ? (
            <>
              <div className={styles.inspectorHeader}>
                <h3 className={styles.inspectorTitle} data-testid="selected-timestamp">
                  Selected · {formatInvestigationTimeLabel(selectedReading.timestampMs, model.timeZone)}
                </h3>
              </div>

              <dl className={styles.readingList} data-testid="selected-readings">
                <dt className={styles.readingTerm}>p50</dt>
                <dd className={styles.readingValue}>{formatLatencyMs(selectedReading.p50Ms)}</dd>
                <dt className={styles.readingTerm}>p95</dt>
                <dd className={styles.readingValue}>{formatLatencyMs(selectedReading.p95Ms)}</dd>
                <dt className={styles.readingTerm}>p99</dt>
                <dd className={styles.readingValue}>{formatLatencyMs(selectedReading.p99Ms)}</dd>
                <dt className={styles.readingTerm}>Requests</dt>
                <dd className={styles.readingValue}>
                  {formatThroughputExact(selectedReading.requestsPerSec)}
                </dd>
                <dt className={styles.readingTerm}>5xx</dt>
                <dd className={styles.readingValue}>
                  {formatErrorRatioPct(selectedReading.errorRatioPct)}
                </dd>
              </dl>

              <div className={styles.inspectorMeta}>
                <span className={styles.availabilityText} data-testid="selected-availability">
                  {selectedReading.available ? "Selected sample available" : "Selected sample missing"}
                </span>
                <span>
                  Window coverage {model.metricCoverage.observedCount}/{model.metricCoverage.expectedCount}
                </span>
                <span>
                  {model.service} · {model.environment}
                </span>
              </div>

              <div className={styles.stepRow}>
                <GammaButton
                  size="sm"
                  variant="quiet"
                  disabled={selectedIndex <= 0}
                  onClick={() => stepSelection(-1)}
                >
                  Previous
                </GammaButton>
                <GammaButton
                  size="sm"
                  variant="quiet"
                  disabled={selectedIndex < 0 || selectedIndex >= model.grid.length - 1}
                  onClick={() => stepSelection(1)}
                >
                  Next
                </GammaButton>
              </div>

              <div className={styles.inspectorActions}>
                <GammaButton
                  size="sm"
                  variant="primary"
                  aria-expanded={showExactData}
                  onClick={() => setShowExactData((open) => !open)}
                >
                  {showExactData ? "Hide exact data" : "Inspect exact data"}
                </GammaButton>
                <GammaButton size="sm" variant="quiet" onClick={clearSelection}>
                  Clear selection
                </GammaButton>
              </div>
            </>
          ) : (
            <>
              <h3 className={styles.inspectorTitle}>Selected observation</h3>
              <p className={styles.gapCaption}>
                {selectionNotice ??
                  "Select any timestamp on the latency or supporting tracks to pin exact values."}
              </p>
              <div className={styles.inspectorMeta}>
                <span>
                  Window coverage {model.metricCoverage.observedCount}/{model.metricCoverage.expectedCount}
                </span>
                <span>
                  {model.service} · {model.environment}
                </span>
              </div>
              <div className={styles.inspectorActions}>
                {model.latest && (
                  <GammaButton
                    size="sm"
                    variant="quiet"
                    onClick={() => selectTimestamp(model.latest!.timestampMs)}
                  >
                    Select latest observation
                  </GammaButton>
                )}
                <GammaButton
                  size="sm"
                  variant="quiet"
                  aria-expanded={showExactData}
                  onClick={() => setShowExactData((open) => !open)}
                >
                  {showExactData ? "Hide exact data" : "Inspect exact data"}
                </GammaButton>
              </div>
            </>
          )}

          {showExactData && (
            <div className={styles.exactDataSection} data-testid="exact-data-panel">
              <div className={styles.exactDataHeader}>
                <span>Exact data · same observation</span>
                <span>
                  {model.metricCoverage.observedCount} observed / {model.metricCoverage.expectedCount} expected
                </span>
              </div>
              <div className={styles.tableWrap}>
                <table className={styles.dataTable}>
                  <thead>
                    <tr>
                      <th scope="col">Time {model.timeZone}</th>
                      <th scope="col">p95</th>
                      <th scope="col">Requests</th>
                      <th scope="col">5xx</th>
                      <th scope="col">Availability</th>
                    </tr>
                  </thead>
                  <tbody>
                    {model.grid.map((row) => {
                      const isRowSelected = row.timestampMs === effectiveSelectedTimestampMs;
                      const label = formatInvestigationTime(row.timestampMs, model.timeZone);
                      return (
                        <tr
                          key={row.timestampMs}
                          data-selected={isRowSelected ? "true" : "false"}
                        >
                          <td>
                            <button
                              type="button"
                              className={styles.rowSelectBtn}
                              onClick={() => selectTimestamp(row.timestampMs)}
                            >
                              {label}
                            </button>
                          </td>
                          <td>{formatLatencyMs(row.p95Ms)}</td>
                          <td>{formatThroughputExact(row.requestsPerSec)}</td>
                          <td>{formatErrorRatioPct(row.errorRatioPct)}</td>
                          <td>{row.available ? "Observed" : "Missing"}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            </div>
          )}
        </aside>

        {/* 5. Aligned supporting tracks sharing exact same authoritative time domain */}
        <div className={styles.supportingStack} data-region="supporting-tracks">
          <section className={styles.trackCard} aria-label="Request throughput">
            <div className={styles.cardHeader}>
              <h3 className={styles.cardTitle}>Request throughput</h3>
            </div>
            <svg
              className={styles.plotSvg}
              viewBox={`0 0 ${VIEW_WIDTH} ${TRACK_HEIGHT}`}
              aria-label={`Request throughput track for ${model.service}, ${timeWindowLabel}`}
              onMouseMove={handlePlotMove}
              onMouseLeave={() => setHoveredTimestampMs(null)}
              onClick={handlePlotClick}
            >
              {requestTicks.map((tick) => {
                const y = mapY(tick, model.domains.requestsMax, TRACK_TOP, TRACK_BOTTOM);
                return (
                  <g key={`req-y-${tick}`}>
                    <line
                      x1={PLOT_LEFT}
                      y1={y}
                      x2={PLOT_RIGHT}
                      y2={y}
                      stroke="var(--gamma-border)"
                      strokeOpacity="0.45"
                    />
                    <text
                      x={PLOT_LEFT - 8}
                      y={y + 3}
                      textAnchor="end"
                      fontSize="9.5"
                      fill="var(--gamma-muted)"
                    >
                      {tick >= 1000 ? `${(tick / 1000).toFixed(1)}k req/s` : `${tick} req/s`}
                    </text>
                  </g>
                );
              })}

              {renderGapBands(TRACK_TOP, TRACK_BOTTOM)}

              {requestPaths.map((d, idx) => (
                <path
                  key={`req-${idx}`}
                  data-series="requests"
                  d={d}
                  fill="none"
                  stroke="var(--gamma-chart-1, #2563eb)"
                  strokeWidth="1.75"
                />
              ))}

              {crosshairX !== null && (
                <g data-testid="throughput-crosshair">
                  <line
                    x1={crosshairX}
                    y1={TRACK_TOP - 2}
                    x2={crosshairX}
                    y2={TRACK_BOTTOM}
                    stroke="var(--gamma-ink)"
                    strokeWidth="1.25"
                  />
                  {activeReading?.requestsPerSec !== null &&
                    activeReading?.requestsPerSec !== undefined && (
                      <circle
                        cx={crosshairX}
                        cy={mapY(
                          activeReading.requestsPerSec,
                          model.domains.requestsMax,
                          TRACK_TOP,
                          TRACK_BOTTOM,
                        )}
                        r="3.5"
                        fill="var(--gamma-chart-1, #2563eb)"
                      />
                    )}
                </g>
              )}

              {timeTicks.map((tick) => (
                <text
                  key={`req-x-${tick}`}
                  x={mapX(tick, model.rangeStartMs, model.rangeEndMs)}
                  y={TRACK_HEIGHT - 6}
                  textAnchor="middle"
                  fontSize="9.5"
                  fill="var(--gamma-muted)"
                >
                  {formatInvestigationTime(tick, model.timeZone)}
                </text>
              ))}
            </svg>
          </section>

          <section className={styles.trackCard} aria-label="5xx response ratio">
            <div className={styles.cardHeader}>
              <h3 className={styles.cardTitle}>5xx response ratio</h3>
            </div>
            <svg
              className={styles.plotSvg}
              viewBox={`0 0 ${VIEW_WIDTH} ${TRACK_HEIGHT}`}
              aria-label={`5xx response ratio track for ${model.service}, ${timeWindowLabel}`}
              onMouseMove={handlePlotMove}
              onMouseLeave={() => setHoveredTimestampMs(null)}
              onClick={handlePlotClick}
            >
              {errorTicks.map((tick) => {
                const y = mapY(tick, model.domains.errorRatioMaxPct, TRACK_TOP, TRACK_BOTTOM);
                return (
                  <g key={`err-y-${tick}`}>
                    <line
                      x1={PLOT_LEFT}
                      y1={y}
                      x2={PLOT_RIGHT}
                      y2={y}
                      stroke="var(--gamma-border)"
                      strokeOpacity="0.45"
                    />
                    <text
                      x={PLOT_LEFT - 8}
                      y={y + 3}
                      textAnchor="end"
                      fontSize="9.5"
                      fill="var(--gamma-muted)"
                    >
                      {tick.toFixed(2)}%
                    </text>
                  </g>
                );
              })}

              {renderGapBands(TRACK_TOP, TRACK_BOTTOM)}

              {errorPaths.map((d, idx) => (
                <path
                  key={`err-${idx}`}
                  data-series="error-ratio"
                  d={d}
                  fill="none"
                  stroke="var(--gamma-status-ok, #0f766e)"
                  strokeWidth="1.75"
                />
              ))}

              {crosshairX !== null && (
                <g data-testid="error-ratio-crosshair">
                  <line
                    x1={crosshairX}
                    y1={TRACK_TOP - 2}
                    x2={crosshairX}
                    y2={TRACK_BOTTOM}
                    stroke="var(--gamma-ink)"
                    strokeWidth="1.25"
                  />
                  {activeReading?.errorRatioPct !== null &&
                    activeReading?.errorRatioPct !== undefined && (
                      <circle
                        cx={crosshairX}
                        cy={mapY(
                          activeReading.errorRatioPct,
                          model.domains.errorRatioMaxPct,
                          TRACK_TOP,
                          TRACK_BOTTOM,
                        )}
                        r="3.5"
                        fill="var(--gamma-status-ok, #0f766e)"
                      />
                    )}
                </g>
              )}

              {timeTicks.map((tick) => (
                <text
                  key={`err-x-${tick}`}
                  x={mapX(tick, model.rangeStartMs, model.rangeEndMs)}
                  y={TRACK_HEIGHT - 6}
                  textAnchor="middle"
                  fontSize="9.5"
                  fill="var(--gamma-muted)"
                >
                  {formatInvestigationTime(tick, model.timeZone)}
                </text>
              ))}
            </svg>
          </section>
        </div>

        {/* 6. Matching returned traces — coverage explicitly separate from metric sample coverage */}
        <section
          className={styles.tracesCard}
          data-region="matching-traces"
          aria-label="Matching returned traces"
        >
          <div className={styles.cardHeader}>
            <h3 className={styles.cardTitle}>Matching returned traces</h3>
            <span className={styles.coverageNote} data-testid="trace-coverage-label">
              {model.traceCoverageLabel}
            </span>
          </div>

          {model.traces.length === 0 ? (
            <p className={styles.gapCaption}>No matching traces returned for this scope.</p>
          ) : (
            <div className={styles.tableWrap}>
              <table className={styles.dataTable}>
                <thead>
                  <tr>
                    <th scope="col">Start {model.timeZone}</th>
                    <th scope="col">Trace ID</th>
                    <th scope="col">Operation</th>
                    <th scope="col">Duration</th>
                    <th scope="col">Span coverage</th>
                  </tr>
                </thead>
                <tbody>
                  {model.traces.map((trace) => (
                    <tr key={trace.traceId}>
                      <td>{formatInvestigationTime(trace.startTimestampMs, model.timeZone, true)}</td>
                      <td className={styles.traceId}>
                        {onSelectTrace ? (
                          <button
                            type="button"
                            className={styles.rowSelectBtn}
                            onClick={() =>
                              onSelectTrace(trace, {
                                service: model.service,
                                environment: model.environment,
                                rangeStartMs: model.rangeStartMs,
                                rangeEndMs: model.rangeEndMs,
                              })
                            }
                          >
                            {trace.traceId}
                          </button>
                        ) : (
                          trace.traceId
                        )}
                      </td>
                      <td className={styles.operationCell}>{trace.operation}</td>
                      <td>{trace.durationMs}ms</td>
                      <td>
                        <span
                          aria-hidden="true"
                          className={`${styles.coverageDot} ${
                            trace.spanCoverage === "complete"
                              ? styles.coverageComplete
                              : styles.coveragePartial
                          }`}
                        />
                        {trace.spanCoverage === "complete" ? "Complete" : "Partial"}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>
    </section>
  );
}
