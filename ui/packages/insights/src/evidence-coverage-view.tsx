"use client";

import { useCallback, useMemo, useRef, useState, type KeyboardEvent } from "react";
import {
  COVERAGE_STATE_META,
  formatSamplingCoverageSummary,
  type EvidenceConclusionItem,
  type EvidenceCoverageCell,
  type EvidenceCoverageMatrix,
  type EvidenceCoverageTrack,
} from "./evidence-coverage";
import styles from "./evidence-coverage-view.module.css";

function formatClockUTC(ms: number): string {
  const d = new Date(ms);
  const hh = String(d.getUTCHours()).padStart(2, "0");
  const mm = String(d.getUTCMinutes()).padStart(2, "0");
  return `${hh}:${mm}`;
}

function formatHalfOpenIntervalUTC(startMs: number, endMs: number): string {
  return `[${formatClockUTC(startMs)}, ${formatClockUTC(endMs)})`;
}

function expectationLabel(track: EvidenceCoverageTrack): string {
  switch (track.expectation.kind) {
    case "expected_bins":
      return `Expected bins (${track.receivedBins}/${track.expectedBins})`;
    case "expected_heartbeat":
      return `Expected heartbeat (${track.receivedBins}/${track.expectedBins})`;
    case "event_driven":
      return "Event-driven (quiet silence ≠ outage)";
    case "none":
      return "No periodic expectation";
  }
}

interface SelectionState {
  scopeKey: string;
  trackId: string;
  startMs: number;
  endMs: number;
  cellBinIndex: number | null;
  conclusionId: string | null;
}

export interface EvidenceCoverageViewProps {
  matrix: EvidenceCoverageMatrix;
  /** Optional initial mode ("matrix" or "table"). */
  initialView?: "matrix" | "table";
}

/**
 * Service × Signal × Time evidence coverage matrix with stable provenance inspector
 * and non-color-only exact table (F03 / #216).
 */
export function EvidenceCoverageView({
  matrix,
  initialView = "matrix",
}: EvidenceCoverageViewProps) {
  const [viewMode, setViewMode] = useState<"matrix" | "table">(initialView);
  const [selectionState, setSelectionState] = useState<SelectionState | null>(null);
  const cellRefs = useRef(new Map<string, HTMLButtonElement | null>());

  // Changing scope (service, environment, region, route, window) automatically invalidates transient selection.
  const activeSelection =
    selectionState && selectionState.scopeKey === matrix.scopeKey ? selectionState : null;

  const selectCell = useCallback(
    (track: EvidenceCoverageTrack, cell: EvidenceCoverageCell) => {
      // If the cell sits inside a coalesced missing_expected gap, highlight the full gap interval.
      const gap =
        cell.state === "missing_expected"
          ? track.missingExpectedIntervals.find(
              (iv) => cell.startMs >= iv.startMs && cell.endMs <= iv.endMs,
            )
          : undefined;
      setSelectionState({
        scopeKey: matrix.scopeKey,
        trackId: track.id,
        startMs: gap?.startMs ?? cell.startMs,
        endMs: gap?.endMs ?? cell.endMs,
        cellBinIndex: cell.binIndex,
        conclusionId: null,
      });
    },
    [matrix.scopeKey],
  );

  const selectConclusion = useCallback(
    (item: EvidenceConclusionItem) => {
      if (!item.trackId) return;
      const track = matrix.tracks.find((t) => t.id === item.trackId);
      if (!track) return;
      const startMs = item.highlightStartMs ?? matrix.windowStartMs;
      const endMs = item.highlightEndMs ?? matrix.windowEndMs;
      setSelectionState((prev) =>
        prev?.scopeKey === matrix.scopeKey && prev.conclusionId === item.id
          ? null
          : {
              scopeKey: matrix.scopeKey,
              trackId: track.id,
              startMs,
              endMs,
              cellBinIndex: null,
              conclusionId: item.id,
            },
      );
    },
    [matrix.scopeKey, matrix.tracks, matrix.windowStartMs, matrix.windowEndMs],
  );

  const handleCellKeyDown = (
    event: KeyboardEvent<HTMLButtonElement>,
    rowIdx: number,
    colIdx: number,
  ) => {
    const rowCount = matrix.tracks.length;
    const colCount = matrix.bins.length;
    let nextRow = rowIdx;
    let nextCol = colIdx;
    switch (event.key) {
      case "ArrowRight":
        nextCol = Math.min(colCount - 1, colIdx + 1);
        break;
      case "ArrowLeft":
        nextCol = Math.max(0, colIdx - 1);
        break;
      case "ArrowDown":
        nextRow = Math.min(rowCount - 1, rowIdx + 1);
        break;
      case "ArrowUp":
        nextRow = Math.max(0, rowIdx - 1);
        break;
      case "Home":
        nextCol = 0;
        break;
      case "End":
        nextCol = colCount - 1;
        break;
      case "Escape":
        event.preventDefault();
        setSelectionState(null);
        return;
      default:
        return;
    }
    if (nextRow !== rowIdx || nextCol !== colIdx) {
      event.preventDefault();
      const targetTrack = matrix.tracks[nextRow];
      const targetBtn = cellRefs.current.get(`${targetTrack.id}:${nextCol}`);
      targetBtn?.focus();
    }
  };

  const selectedTrack = useMemo(
    () => (activeSelection ? matrix.tracks.find((t) => t.id === activeSelection.trackId) ?? null : null),
    [activeSelection, matrix.tracks],
  );

  const selectedCell = useMemo(() => {
    if (!activeSelection || !selectedTrack) return null;
    if (activeSelection.cellBinIndex !== null) {
      return selectedTrack.cells[activeSelection.cellBinIndex] ?? null;
    }
    return (
      selectedTrack.cells.find(
        (c) => c.startMs >= activeSelection.startMs && c.startMs < activeSelection.endMs,
      ) ?? selectedTrack.cells[0] ?? null
    );
  }, [activeSelection, selectedTrack]);

  const metricsTrack = useMemo(
    () => matrix.tracks.find((t) => t.expectation.kind === "expected_bins"),
    [matrix.tracks],
  );
  const traceTracks = useMemo(
    () => matrix.tracks.filter((t) => t.sampling !== undefined),
    [matrix.tracks],
  );
  const uninstrumentedTracks = useMemo(
    () => matrix.tracks.filter((t) => t.instrumentation === "uninstrumented"),
    [matrix.tracks],
  );

  const scopeDisplay = [
    matrix.scope.service,
    matrix.scope.environment,
    matrix.scope.region,
    matrix.scope.route,
  ]
    .filter(Boolean)
    .join(" / ");

  // Exact table rows: coalesce contiguous equal-state cells per track into crisp readable rows.
  const exactTableRows = useMemo(() => {
    const rows: {
      key: string;
      track: EvidenceCoverageTrack;
      startMs: number;
      endMs: number;
      state: EvidenceCoverageCell["state"];
      label: string;
    }[] = [];
    for (const track of matrix.tracks) {
      for (const cell of track.cells) {
        const last = rows[rows.length - 1];
        if (last && last.track.id === track.id && last.state === cell.state && last.endMs === cell.startMs) {
          last.endMs = cell.endMs;
        } else {
          rows.push({
            key: `${track.id}:${cell.startMs}`,
            track,
            startMs: cell.startMs,
            endMs: cell.endMs,
            state: cell.state,
            label: cell.label,
          });
        }
      }
    }
    return rows;
  }, [matrix.tracks]);

  return (
    <div className={styles.root} data-evidence-coverage-view="">
      <div className={styles.scopeBar}>
        <div className={styles.scopeMeta}>
          <span className={styles.scopeItem}>
            <span className={styles.scopeLabel}>Scope</span>
            <span className={styles.scopeValue}>{scopeDisplay}</span>
          </span>
          <span className={styles.scopeItem}>
            <span className={styles.scopeLabel}>Interval</span>
            <span className={styles.scopeValue}>
              {formatHalfOpenIntervalUTC(matrix.windowStartMs, matrix.windowEndMs)} UTC
            </span>
          </span>
          {metricsTrack && (
            <span className={styles.scopeItem} data-metrics-coverage-summary="">
              <span className={styles.scopeLabel}>Metrics</span>
              <span className={styles.scopeValue}>
                {metricsTrack.receivedBins}/{metricsTrack.expectedBins} expected{" "}
                {Math.round(matrix.binMs / 60_000)}-minute bins
              </span>
            </span>
          )}
        </div>

        <div className={styles.viewToggle} role="group" aria-label="Coverage display mode">
          <button
            type="button"
            className={styles.toggleButton}
            aria-pressed={viewMode === "matrix"}
            onClick={() => setViewMode("matrix")}
          >
            Matrix
          </button>
          <button
            type="button"
            className={styles.toggleButton}
            aria-pressed={viewMode === "table"}
            onClick={() => setViewMode("table")}
          >
            Exact table
          </button>
        </div>
      </div>

      <div className={styles.workspace}>
        <div className={styles.primaryColumn}>
          <section className={styles.card} aria-label="Service by signal by time coverage">
            <div className={styles.cardHeader}>
              <h3 className={styles.cardTitle}>
                Service × Signal × Time ({Math.round(matrix.binMs / 60_000)}-min bins)
              </h3>
              <div className={styles.legend} aria-label="Coverage states">
                {(["received", "missing_expected", "sampled", "uninstrumented", "zero_valued", "failed", "no_data"] as const).map(
                  (state) => (
                    <span key={state} className={styles.legendItem}>
                      <span className={styles.glyphChip} data-state={state} aria-hidden="true">
                        {COVERAGE_STATE_META[state].glyph}
                      </span>
                      <span>{COVERAGE_STATE_META[state].label}</span>
                    </span>
                  ),
                )}
              </div>
            </div>

            {viewMode === "matrix" ? (
              <div className={styles.matrixScroll}>
                <table className={styles.matrixTable} role="grid" aria-label="Evidence coverage matrix">
                  <thead>
                    <tr>
                      <th scope="col" className={styles.leftCol}>Service</th>
                      <th scope="col" className={styles.leftCol}>Signal</th>
                      {matrix.bins.map((bin) => (
                        <th key={bin.index} scope="col">
                          {formatClockUTC(bin.startMs)}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {matrix.tracks.map((track, rowIdx) => {
                      const rowHighlighted = activeSelection?.trackId === track.id;
                      return (
                        <tr
                          key={track.id}
                          className={styles.trackRow}
                          data-track-id={track.id}
                          data-row-highlighted={rowHighlighted ? "true" : "false"}
                        >
                          <td className={styles.serviceCell}>{track.service}</td>
                          <td className={styles.signalCell}>{track.signal}</td>
                          {track.cells.map((cell, colIdx) => {
                            const isSelected =
                              activeSelection?.trackId === track.id &&
                              activeSelection.cellBinIndex === cell.binIndex;
                            const isHighlighted =
                              activeSelection?.trackId === track.id &&
                              cell.startMs >= activeSelection.startMs &&
                              cell.startMs < activeSelection.endMs;
                            return (
                              <td key={cell.binIndex} className={styles.cellWrap}>
                                <button
                                  ref={(el) => {
                                    if (el) cellRefs.current.set(`${track.id}:${colIdx}`, el);
                                    else cellRefs.current.delete(`${track.id}:${colIdx}`);
                                  }}
                                  type="button"
                                  className={styles.cellButton}
                                  data-coverage-cell={`${track.id}:${colIdx}`}
                                  data-cell-state={cell.state}
                                  data-selected={isSelected ? "true" : "false"}
                                  data-interval-highlighted={isHighlighted ? "true" : "false"}
                                  aria-pressed={isSelected || isHighlighted}
                                  aria-label={`${track.service} ${track.signal} ${formatHalfOpenIntervalUTC(cell.startMs, cell.endMs)} UTC: ${cell.label}`}
                                  onClick={() => selectCell(track, cell)}
                                  onKeyDown={(e) => handleCellKeyDown(e, rowIdx, colIdx)}
                                >
                                  <span
                                    className={styles.glyphChip}
                                    data-state={cell.state}
                                    aria-hidden="true"
                                  >
                                    {cell.glyph}
                                  </span>
                                </button>
                              </td>
                            );
                          })}
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            ) : (
              <div className={styles.matrixScroll}>
                <table className={styles.exactTable} aria-label="Exact evidence coverage table">
                  <thead>
                    <tr>
                      <th scope="col">Service</th>
                      <th scope="col">Signal</th>
                      <th scope="col">Interval UTC</th>
                      <th scope="col">State</th>
                      <th scope="col">Policy / Sampling</th>
                      <th scope="col">Source query</th>
                    </tr>
                  </thead>
                  <tbody>
                    {exactTableRows.map((row) => {
                      const sampling = row.track.sampling
                        ? formatSamplingCoverageSummary(row.track.sampling)
                        : null;
                      return (
                        <tr key={row.key} data-exact-row={row.track.id}>
                          <td>{row.track.service}</td>
                          <td className={styles.mono}>{row.track.signal}</td>
                          <td className={styles.mono}>
                            {formatHalfOpenIntervalUTC(row.startMs, row.endMs)}
                          </td>
                          <td>
                            <span data-state-text={row.state}>
                              {COVERAGE_STATE_META[row.state].glyph} {row.label}
                            </span>
                          </td>
                          <td>
                            {sampling
                              ? `Sampling policy: ${sampling.policyText} · Collection coverage: ${sampling.coverageText}`
                              : expectationLabel(row.track)}
                          </td>
                          <td className={styles.mono}>{row.track.query ?? "—"}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </section>

          {matrix.conclusions.length > 0 && (
            <section className={styles.card} aria-label="Evidence separation">
              <h3 className={styles.cardTitle}>Evidence</h3>
              <ul className={styles.evidenceList}>
                {matrix.conclusions.map((item) => {
                  const kindLabel =
                    item.kind === "observed"
                      ? "Observed"
                      : item.kind === "candidate_explanation"
                        ? "Candidate explanation"
                        : "Missing evidence";
                  const pressed = activeSelection?.conclusionId === item.id;
                  return (
                    <li key={item.id}>
                      <button
                        type="button"
                        className={styles.evidenceItem}
                        aria-pressed={pressed}
                        data-evidence-kind={item.kind}
                        onClick={() => selectConclusion(item)}
                      >
                        <span className={styles.evidenceKind}>{kindLabel}</span>
                        <span>{item.text}</span>
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          )}
        </div>

        <aside
          className={`${styles.card} ${styles.inspector}`}
          role="region"
          aria-label="Selected source provenance inspector"
          data-provenance-inspector=""
        >
          <div className={styles.cardHeader}>
            <h3 className={styles.cardTitle}>Selected source</h3>
            {activeSelection && (
              <button
                type="button"
                className={styles.toggleButton}
                onClick={() => setSelectionState(null)}
              >
                Clear
              </button>
            )}
          </div>

          {selectedTrack && selectedCell && activeSelection ? (
            <>
              <dl className={styles.inspectorList}>
                <dt>Interval</dt>
                <dd>{formatHalfOpenIntervalUTC(activeSelection.startMs, activeSelection.endMs)} UTC</dd>
                <dt>Service</dt>
                <dd>{selectedTrack.service}</dd>
                <dt>Signal</dt>
                <dd>{selectedTrack.signal}</dd>
                <dt>Status</dt>
                <dd data-inspector-status={selectedCell.state}>
                  {selectedCell.detail ?? selectedCell.label}
                </dd>
                <dt>Expectation</dt>
                <dd>{expectationLabel(selectedTrack)}</dd>
                {selectedTrack.providerId && (
                  <>
                    <dt>Provider</dt>
                    <dd>{selectedTrack.providerId}</dd>
                  </>
                )}
                {selectedCell.failureCode && (
                  <>
                    <dt>Failure code</dt>
                    <dd>{selectedCell.failureCode}</dd>
                  </>
                )}
              </dl>

              {selectedTrack.query && (
                <div className={styles.sectionDivider}>
                  <h4 className={styles.subHeading}>Source query</h4>
                  <pre className={styles.queryBox}>{selectedTrack.query}</pre>
                </div>
              )}
            </>
          ) : (
            <p className={styles.disclaimer}>
              Select a cell in the matrix or an evidence item to inspect its exact interval, policy, and source query.
            </p>
          )}

          {traceTracks.length > 0 && (
            <div className={styles.sectionDivider} data-trace-sampling-section="">
              <h4 className={styles.subHeading}>Traces</h4>
              {traceTracks.slice(0, 1).map((t) => {
                const summary = formatSamplingCoverageSummary(t.sampling!);
                return (
                  <dl key={t.id} className={styles.inspectorList}>
                    <dt>Sampling policy</dt>
                    <dd>{summary.policyText}</dd>
                    <dt>Collection coverage</dt>
                    <dd>{summary.coverageText}</dd>
                  </dl>
                );
              })}
            </div>
          )}

          {uninstrumentedTracks.length > 0 && (
            <div className={styles.sectionDivider} data-external-dependencies-section="">
              <h4 className={styles.subHeading}>External dependencies</h4>
              <dl className={styles.inspectorList}>
                {Array.from(new Set(uninstrumentedTracks.map((t) => t.service))).map((svc) => (
                  <div key={svc} style={{ display: "contents" }}>
                    <dt>{svc}</dt>
                    <dd>Uninstrumented</dd>
                  </div>
                ))}
              </dl>
            </div>
          )}

          <p className={styles.disclaimer}>
            The matrix describes available evidence, not inferred health or root cause.
          </p>
        </aside>
      </div>
    </div>
  );
}
