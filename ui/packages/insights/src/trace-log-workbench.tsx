"use client";

import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import type { EvidenceCoverageMatrix, EvidenceScope } from "./evidence-coverage";
import { GammaButton } from "./gamma/button";
import type { Span } from "./trace-fetcher";
import {
  buildRelatedLogRequest,
  classifyRelatedLogError,
  evaluateSpanLogCoverage,
  externalInstrumentationNote,
  extractLogRowsFromQueryResult,
  formatHalfOpenUtcHm,
  formatUtcMillis,
  spanRemotePeer,
  spanTimingSummary,
  type CorrelatedLogRow,
  type RelatedLogCorrelationMode,
  type RelatedLogFetcher,
  type RelatedLogStatus,
} from "./trace-log-correlation";
import "./lazy-style-boundary.css?trace-log-workbench"
import styles from "./trace-log-workbench.module.css";

interface QueryOutcome {
  requestKey: string;
  status: RelatedLogStatus;
  mode: RelatedLogCorrelationMode;
  rows: CorrelatedLogRow[];
  truncated: boolean;
  message?: string;
}

export interface TraceLogWorkbenchProps {
  traceId: string;
  spans: readonly Span[];
  scope?: EvidenceScope;
  coverageMatrix?: EvidenceCoverageMatrix;
  /** Optional explicit related-log query executor. Never invoked on hover or span selection. */
  relatedLogFetcher?: RelatedLogFetcher;
  /** Optional preselected span ID (falls back to first span). */
  initialSpanId?: string;
}

/**
 * Selected-span inspector and explicit bounded related-log correlation workbench (F06 / #217).
 * Preserves exact span offset/duration/UTC arithmetic, separates exact ID correlation from
 * approximate service+time search, cancels superseded queries, and surfaces #216 coverage gaps
 * instead of falsely reporting "no errors".
 */
export function TraceLogWorkbench({
  traceId,
  spans,
  scope,
  coverageMatrix,
  relatedLogFetcher,
  initialSpanId,
}: TraceLogWorkbenchProps) {
  const modeGroupId = useId();
  const scopeKey = `${traceId}|${scope?.service ?? ""}|${scope?.environment ?? ""}|${scope?.region ?? ""}|${scope?.route ?? ""}`;

  const sortedSpans = useMemo(
    () => [...spans].sort((a, b) => a.startTime - b.startTime || a.spanId.localeCompare(b.spanId)),
    [spans],
  );
  const traceStartMs = useMemo(
    () => (sortedSpans.length ? Math.min(...sortedSpans.map((s) => s.startTime)) : 0),
    [sortedSpans],
  );
  const traceEndMs = useMemo(
    () =>
      sortedSpans.length
        ? Math.max(...sortedSpans.map((s) => s.startTime + Math.max(0, s.durationMs)))
        : 0,
    [sortedSpans],
  );
  const traceDurationMs = Math.max(0, traceEndMs - traceStartMs);

  const [selectedState, setSelectedState] = useState<{ traceId: string; spanId: string } | null>(
    () => (initialSpanId ? { traceId, spanId: initialSpanId } : null),
  );
  const [mode, setMode] = useState<RelatedLogCorrelationMode>("exact_id");
  const [outcome, setOutcome] = useState<QueryOutcome | null>(null);
  const inflightRef = useRef<AbortController | null>(null);

  const selectedSpanId = useMemo(() => {
    if (selectedState && selectedState.traceId === traceId && sortedSpans.some((s) => s.spanId === selectedState.spanId)) {
      return selectedState.spanId;
    }
    if (initialSpanId && sortedSpans.some((s) => s.spanId === initialSpanId)) {
      return initialSpanId;
    }
    return sortedSpans[0]?.spanId ?? null;
  }, [selectedState, traceId, sortedSpans, initialSpanId]);

  const selectedSpan = useMemo(
    () => (selectedSpanId ? sortedSpans.find((s) => s.spanId === selectedSpanId) ?? null : null),
    [selectedSpanId, sortedSpans],
  );

  const currentRequestKey = `${scopeKey}|${selectedSpanId ?? ""}|${mode}`;

  // Cancel any in-flight related-log query whenever selection, mode, scope, or mount changes.
  useEffect(() => {
    return () => {
      inflightRef.current?.abort();
      inflightRef.current = null;
    };
  }, [currentRequestKey]);

  const activeOutcome =
    outcome && outcome.requestKey === currentRequestKey ? outcome : null;

  const spanCoverage = useMemo(
    () => (selectedSpan ? evaluateSpanLogCoverage(selectedSpan, coverageMatrix) : { unavailable: false }),
    [selectedSpan, coverageMatrix],
  );

  const cancelQuery = useCallback(() => {
    inflightRef.current?.abort();
    inflightRef.current = null;
    setOutcome(null);
  }, []);

  const runRelatedLogQuery = useCallback(() => {
    if (!selectedSpan) return;
    inflightRef.current?.abort();
    inflightRef.current = null;

    const built = buildRelatedLogRequest({
      traceId,
      span: selectedSpan,
      mode,
      scope,
    });
    if (!built.ok) {
      setOutcome({
        requestKey: currentRequestKey,
        status: "absent_correlation_ids",
        mode,
        rows: [],
        truncated: false,
        message: built.message,
      });
      return;
    }

    if (!relatedLogFetcher) {
      setOutcome({
        requestKey: currentRequestKey,
        status: spanCoverage.unavailable ? "unavailable_coverage" : "error",
        mode,
        rows: [],
        truncated: false,
        message: spanCoverage.unavailable
          ? `Collection coverage unavailable over ${formatHalfOpenUtcHm(spanCoverage.interval!.startMs, spanCoverage.interval!.endMs)} UTC for ${spanCoverage.service}.`
          : "No authorized logs provider is configured for this trace.",
      });
      return;
    }

    const controller = new AbortController();
    inflightRef.current = controller;
    const keyAtLaunch = currentRequestKey;
    setOutcome({
      requestKey: keyAtLaunch,
      status: "loading",
      mode,
      rows: [],
      truncated: false,
    });

    relatedLogFetcher(built.request, controller.signal).then(
      (result) => {
        if (controller.signal.aborted) return;
        inflightRef.current = null;
        const rows = extractLogRowsFromQueryResult(result, mode);
        const resultCoverageMissing =
          result.coverage?.state === "missing_expected" ||
          result.coverage?.state === "uninstrumented";

        if (rows.length > 0) {
          setOutcome({
            requestKey: keyAtLaunch,
            status: "matched",
            mode,
            rows,
            truncated: Boolean(result.truncated),
          });
          return;
        }

        // CRITICAL INVARIANT (#217 / F06): Never display "no errors" or "no matching logs" when coverage is unavailable!
        if (spanCoverage.unavailable || resultCoverageMissing) {
          const gap = spanCoverage.interval ?? result.coverage?.gaps?.[0];
          const intervalLabel = gap ? `${formatHalfOpenUtcHm(gap.startMs, gap.endMs)} UTC` : "the selected interval";
          setOutcome({
            requestKey: keyAtLaunch,
            status: "unavailable_coverage",
            mode,
            rows: [],
            truncated: false,
            message: `Collection coverage unavailable over ${intervalLabel} (${spanCoverage.service ?? "expected heartbeat-log"}). Missing collection is not evidence of no errors.`,
          });
          return;
        }

        setOutcome({
          requestKey: keyAtLaunch,
          status: "no_matches",
          mode,
          rows: [],
          truncated: false,
          message:
            mode === "exact_id"
              ? "No matching logs returned for the verified trace/span identifier."
              : "No matching logs returned for the approximate service and time window.",
        });
      },
      (err) => {
        if (controller.signal.aborted) return;
        inflightRef.current = null;
        const kind = classifyRelatedLogError(err);
        if (kind === "aborted") return;
        setOutcome({
          requestKey: keyAtLaunch,
          status: kind === "unauthorized" ? "unauthorized" : "error",
          mode,
          rows: [],
          truncated: false,
          message:
            kind === "unauthorized"
              ? "Authorization failed when querying the logs provider for this scope."
              : err instanceof Error
                ? err.message
                : "Related-log query failed.",
        });
      },
    );
  }, [selectedSpan, traceId, mode, scope, currentRequestKey, relatedLogFetcher, spanCoverage]);

  const timing = selectedSpan ? spanTimingSummary(selectedSpan, traceStartMs) : null;
  const remotePeer = selectedSpan ? spanRemotePeer(selectedSpan) : null;
  const instrumentationNote = selectedSpan ? externalInstrumentationNote(selectedSpan) : null;
  const extent = Math.max(traceDurationMs, 0.001);

  return (
    <div className={styles.workbench} data-trace-log-workbench="" data-trace-id={traceId}>
      <div className={styles.topGrid}>
        <div className={styles.leftStack}>
          <section className={styles.card} aria-label="Trace spans">
            <div className={styles.cardHeader}>
              <h3 className={styles.cardTitle}>Trace spans ({sortedSpans.length})</h3>
              <span className={styles.scopeTag}>
                {formatUtcMillis(traceStartMs)} UTC · {traceDurationMs.toLocaleString("en-US")} ms
              </span>
            </div>

            <div className={styles.spanTableWrap}>
              <table className={styles.spanTable} aria-label="Trace span list">
                <thead>
                  <tr>
                    <th scope="col">Span</th>
                    <th scope="col">Kind</th>
                    <th scope="col">Remote peer</th>
                    <th scope="col">Start / offset</th>
                    <th scope="col">Duration</th>
                    <th scope="col">End (UTC)</th>
                  </tr>
                </thead>
                <tbody>
                  {sortedSpans.map((span, idx) => {
                    const st = spanTimingSummary(span, traceStartMs);
                    const peer = spanRemotePeer(span);
                    const isSelected = span.spanId === selectedSpanId;
                    const kindLabel = span.kind || (idx === 0 && !span.parentSpanId ? "root" : "internal");
                    return (
                      <tr
                        key={span.spanId}
                        className={styles.spanRow}
                        data-span-row={span.spanId}
                        data-selected={isSelected ? "true" : "false"}
                      >
                        <td>
                          <button
                            type="button"
                            className={styles.spanSelectBtn}
                            aria-pressed={isSelected}
                            onClick={() => setSelectedState({ traceId, spanId: span.spanId })}
                          >
                            <span>{span.service || span.operation}</span>
                          </button>
                        </td>
                        <td className={styles.mono}>{kindLabel}</td>
                        <td className={styles.mono}>{peer ?? "—"}</td>
                        <td className={styles.mono}>
                          {st.startOffsetMs === 0 ? st.startUtcClock : `+${Math.round(st.startOffsetMs)} ms`}
                        </td>
                        <td className={styles.mono}>{Math.round(st.durationMs).toLocaleString("en-US")} ms</td>
                        <td className={styles.mono}>{st.endUtcClock}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>

            {sortedSpans.length > 0 && (
              <div className={styles.sectionDivider} aria-label="Trace timeline schematic">
                {sortedSpans.map((span) => {
                  const st = spanTimingSummary(span, traceStartMs);
                  const leftPct = Math.max(0, (st.startOffsetMs / extent) * 100);
                  const widthPct = Math.max(2, (st.durationMs / extent) * 100);
                  return (
                    <div key={`bar-${span.spanId}`} className={styles.waterfallTrackRow}>
                      <span className={styles.mono}>{span.service || span.operation}</span>
                      <div className={styles.waterfallTrack}>
                        <span
                          className={styles.waterfallBar}
                          data-status={span.status}
                          style={{ left: `${leftPct.toFixed(2)}%`, width: `${Math.min(100 - leftPct, widthPct).toFixed(2)}%` }}
                        >
                          {Math.round(st.durationMs).toLocaleString("en-US")} ms
                        </span>
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </section>

          <section
            className={styles.card}
            role="region"
            aria-label="Related logs"
            data-related-logs-region=""
          >
            <div className={styles.cardHeader}>
              <h3 className={styles.cardTitle}>Related logs</h3>
              {activeOutcome && activeOutcome.status === "matched" && (
                <span
                  className={styles.matchBadge}
                  data-correlation-mode={activeOutcome.mode}
                >
                  {activeOutcome.mode === "exact_id"
                    ? "Verified trace/span ID match"
                    : "Approximate service + time search"}
                </span>
              )}
            </div>

            {(!activeOutcome || activeOutcome.status === "not_queried") && (
              <div
                className={styles.statusBox}
                data-log-status={spanCoverage.unavailable ? "unavailable_coverage" : "not_queried"}
              >
                <strong>
                  {spanCoverage.unavailable ? "Not queried · Coverage unavailable" : "Not queried"}
                </strong>
                <span>
                  {spanCoverage.unavailable && spanCoverage.interval
                    ? `Collection coverage incomplete over selected interval. Expected ${spanCoverage.signal ?? "heartbeat-log"} gap belongs to ${spanCoverage.service} and is ${formatHalfOpenUtcHm(spanCoverage.interval.startMs, spanCoverage.interval.endMs)} UTC. A gap is not evidence of no errors.`
                    : "Run related-log query explicitly to fetch bounded logs for the selected span."}
                </span>
              </div>
            )}

            {activeOutcome?.status === "loading" && (
              <div className={styles.statusBox} role="status" data-log-status="loading">
                <strong>Running bounded related-log query…</strong>
                <div>
                  <GammaButton size="sm" variant="ghost" onClick={cancelQuery}>
                    Cancel query
                  </GammaButton>
                </div>
              </div>
            )}

            {activeOutcome &&
              (activeOutcome.status === "unavailable_coverage" ||
                activeOutcome.status === "absent_correlation_ids" ||
                activeOutcome.status === "unauthorized" ||
                activeOutcome.status === "error" ||
                activeOutcome.status === "no_matches") && (
                <div
                  className={styles.statusBox}
                  role={activeOutcome.status === "error" || activeOutcome.status === "unauthorized" ? "alert" : "status"}
                  data-log-status={activeOutcome.status}
                >
                  <strong>
                    {activeOutcome.status === "unavailable_coverage"
                      ? "Unavailable coverage"
                      : activeOutcome.status === "absent_correlation_ids"
                        ? "Absent correlation identifiers"
                        : activeOutcome.status === "unauthorized"
                          ? "Authorization denied"
                          : activeOutcome.status === "no_matches"
                            ? "No matching logs"
                            : "Related-log query failed"}
                  </strong>
                  <span>{activeOutcome.message}</span>
                </div>
              )}

            {activeOutcome?.status === "matched" && (
              <>
                {activeOutcome.truncated && (
                  <div className={styles.statusBox} role="status" data-log-partial="true">
                    <strong>Partial result</strong>
                    <span>Showing bounded subset of matching logs ({activeOutcome.rows.length} rows returned).</span>
                  </div>
                )}
                <table className={styles.logList} aria-label="Correlated log entries">
                  <thead>
                    <tr>
                      <th scope="col">Time (UTC)</th>
                      <th scope="col">Level</th>
                      <th scope="col">Service</th>
                      <th scope="col">Message</th>
                    </tr>
                  </thead>
                  <tbody>
                    {activeOutcome.rows.map((row, idx) => (
                      <tr key={`${row.timestampMs}-${idx}`} data-log-row-mode={row.correlationMode}>
                        <td className={styles.mono}>{formatUtcMillis(row.timestampMs)}</td>
                        <td className={styles.mono}>{row.level}</td>
                        <td className={styles.mono}>{row.service}</td>
                        <td className={styles.logMessage}>{row.message}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </>
            )}
          </section>
        </div>

        <aside
          className={styles.card}
          role="region"
          aria-label="Selected span inspector"
          data-selected-span-inspector=""
        >
          <h3 className={styles.cardTitle}>
            {selectedSpan?.kind === "client" ? "Selected client span" : "Selected span"}
          </h3>

          {selectedSpan && timing ? (
            <>
              <dl className={styles.inspectorList}>
                <dt>Span ID</dt>
                <dd>{selectedSpan.spanId}</dd>
                <dt>Service</dt>
                <dd>{selectedSpan.service || "unknown"}</dd>
                <dt>Operation</dt>
                <dd>{selectedSpan.operation || "Unnamed span"}</dd>
                <dt>Span kind</dt>
                <dd>{selectedSpan.kind || (selectedSpan.parentSpanId ? "internal" : "root")}</dd>
                <dt>Remote peer</dt>
                <dd>{remotePeer ?? "—"}</dd>
                <dt>Start offset</dt>
                <dd>+{Math.round(timing.startOffsetMs)} ms</dd>
                <dt>Duration</dt>
                <dd>{Math.round(timing.durationMs).toLocaleString("en-US")} ms</dd>
                <dt>End (UTC)</dt>
                <dd>{timing.endUtcClock} UTC</dd>
                <dt>Span outcome</dt>
                <dd>{selectedSpan.status === "unknown" ? "Not specified" : selectedSpan.status}</dd>
              </dl>

              {instrumentationNote && (
                <p className={styles.caveat} data-external-instrumentation-note="">
                  {instrumentationNote}
                </p>
              )}

              <div className={styles.sectionDivider}>
                <h4 className={styles.subHeading}>Correlate evidence</h4>
                <fieldset className={styles.modeGroup} aria-label="Log correlation mode">
                  <label className={styles.modeOption}>
                    <input
                      type="radio"
                      name={`${modeGroupId}-mode`}
                      value="exact_id"
                      checked={mode === "exact_id"}
                      onChange={() => setMode("exact_id")}
                    />
                    <div>
                      <strong>By exact identifier</strong>
                      <span>Use the verified trace/span identifier from this trace.</span>
                    </div>
                  </label>
                  <label className={styles.modeOption}>
                    <input
                      type="radio"
                      name={`${modeGroupId}-mode`}
                      value="approximate_service_time"
                      checked={mode === "approximate_service_time"}
                      onChange={() => setMode("approximate_service_time")}
                    />
                    <div>
                      <strong>By approximate service/time</strong>
                      <span>Search using the selected service and bounded span window.</span>
                    </div>
                  </label>
                </fieldset>
              </div>

              <div className={styles.sectionDivider}>
                <h4 className={styles.subHeading}>Related-log query</h4>
                <div className={styles.actionRow}>
                  <GammaButton
                    size="sm"
                    variant="primary"
                    disabled={activeOutcome?.status === "loading"}
                    onClick={runRelatedLogQuery}
                  >
                    Run related-log query
                  </GammaButton>
                </div>
              </div>
            </>
          ) : (
            <p className={styles.caveat}>Select a span to inspect its bounds and correlate related logs.</p>
          )}
        </aside>
      </div>
    </div>
  );
}
