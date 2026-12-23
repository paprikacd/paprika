import { lazy, Suspense, useState } from "react";
import { formatTimeTick, fullDateTimeFormat } from "./chart-data";
import type { ExecutedQuery } from "./use-explorer";
import { LazyPanelBoundary } from "./lazy-panel";
import { formatMetric } from "./units";
import { validTimestamp } from "./widget-context";
import "./lazy-style-boundary.css?explorer";
import styles from "./explorer.module.css";

const TraceDialog = lazy(() => import("./trace-dialog").then((module) => ({ default: module.TraceDialog })));

const FAILED = /^(error|fail|failed|failure|status_code_error)$/i;
const TRACE_ID = /^[a-fA-F0-9]{12,64}$/;

/** The requests found, over the time asked about: further right is later, higher took longer. Choosing one opens it. */
export function ExplorerRequests({ executed }: { executed: ExecutedQuery }) {
  const [open, setOpen] = useState<string>();
  const { start, end } = executed;
  const traces = (executed.result.traces ?? []).filter((trace) =>
    validTimestamp(trace.startTime) && Number.isFinite(trace.durationMs) && trace.durationMs >= 0 &&
    trace.startTime >= start * 1000 && trace.startTime <= end * 1000);
  if (!traces.length) return null;
  const longest = Math.max(...traces.map((trace) => trace.durationMs), 0.001);
  const chosen = traces.find((trace) => trace.traceId === open);
  return (
    <div className={styles.requests}>
      <p className={styles.quiet}>{formatMetric(longest, "ms")}, the longest</p>
      <div role="group" aria-label="Requests over time" className={styles.requestPlot}>
        {traces.map((trace, index) => {
          const failed = FAILED.test(trace.status.trim());
          return (
            <button
              key={`${trace.traceId}-${index}`}
              type="button"
              data-failed={failed || undefined}
              disabled={!TRACE_ID.test(trace.traceId)}
              style={{ left: `${(trace.startTime / 1000 - start) / (end - start) * 100}%`, bottom: `${trace.durationMs / longest * 100}%` }}
              aria-label={`Open ${trace.operation || trace.service || trace.traceId}, ${formatMetric(trace.durationMs, "ms")}${failed ? ", failed" : ""}, ${fullDateTimeFormat.format(new Date(trace.startTime))}`}
              title={`${trace.operation || trace.service || trace.traceId}, ${formatMetric(trace.durationMs, "ms")}`}
              onClick={() => setOpen(trace.traceId)}
            >
              <i aria-hidden="true" />
            </button>
          );
        })}
      </div>
      <div className={styles.requestTicks} aria-hidden="true">
        {[0, 1 / 3, 2 / 3, 1].map((fraction) => <span key={fraction}>{formatTimeTick((start + (end - start) * fraction) * 1000, (end - start) * 1000)}</span>)}
      </div>
      {chosen ? (
        <LazyPanelBoundary label="Trace detail" onClose={() => setOpen(undefined)}>
          <Suspense fallback={null}>
            <TraceDialog traceId={chosen.traceId} trace={chosen} onClose={() => setOpen(undefined)} />
          </Suspense>
        </LazyPanelBoundary>
      ) : null}
    </div>
  );
}
