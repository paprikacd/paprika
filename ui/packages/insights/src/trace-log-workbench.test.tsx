// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { buildEvidenceCoverageMatrix } from "./evidence-coverage";
import type { QueryResult } from "./schema";
import type { Span } from "./trace-fetcher";
import {
  buildRelatedLogRequest,
  evaluateSpanLogCoverage,
  spanTimingSummary,
  type RelatedLogFetcher,
} from "./trace-log-correlation";
import { TraceLogWorkbench } from "./trace-log-workbench";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const TRACE_ID = "7f9a2e6d6b0a1234567890abcdef1234";
const ROOT_SPAN_ID = "1111111111111111";
const CLIENT_SPAN_ID = "2222222222222222";
const T_TRACE_START = Date.UTC(2026, 10, 11, 9, 46, 59, 0); // 09:46:59.000 UTC
const T_0941 = Date.UTC(2026, 10, 11, 9, 41, 0);
const T_0947 = Date.UTC(2026, 10, 11, 9, 47, 0);
const T_0950 = Date.UTC(2026, 10, 11, 9, 50, 0);
const T_0953 = Date.UTC(2026, 10, 11, 9, 53, 0);

/** Exact F06 fixture (docs/design/feature-catalogue/fixtures/f06.json / #217). */
const F06_SPANS: Span[] = [
  {
    spanId: ROOT_SPAN_ID,
    kind: "server",
    service: "checkout-api",
    operation: "POST /checkout",
    startTime: T_TRACE_START,
    durationMs: 1892,
    status: "error",
  },
  {
    spanId: CLIENT_SPAN_ID,
    parentSpanId: ROOT_SPAN_ID,
    kind: "client",
    service: "payment-svc",
    operation: "POST /authorize",
    startTime: T_TRACE_START + 873,
    durationMs: 612, // ends at 09:47:00.485 UTC (inside [09:47, 09:50) heartbeat gap!)
    status: "unknown",
    attributes: [{ key: "peer.service", value: "bank-gateway" }],
  },
];

function buildF03GapCoverage() {
  return buildEvidenceCoverageMatrix({
    scope: { service: "checkout-api", environment: "production", region: "eu-west-1", route: "/checkout" },
    windowStartMs: T_0941,
    windowEndMs: T_0953,
    binMs: 60_000,
    tracks: [
      {
        id: "payment-heartbeat-log",
        service: "payment-svc",
        signal: "heartbeat-log",
        expectation: { kind: "expected_heartbeat", binSeconds: 60 },
        receivedIntervals: [
          { startMs: T_0941, endMs: T_0947 },
          { startMs: T_0950, endMs: T_0953 },
        ],
        absentIntervals: [{ startMs: T_0947, endMs: T_0950 }],
      },
    ],
  });
}

describe("trace-log correlation math & coverage (#217 / F06)", () => {
  it("reconciles exact F06 timing arithmetic (1,892 ms trace, +873 ms offset, 612 ms duration, 09:47:00.485 UTC end) and detects heartbeat gap", () => {
    const clientSpan = F06_SPANS[1];
    const timing = spanTimingSummary(clientSpan, T_TRACE_START);
    expect(timing.startOffsetMs).toBe(873);
    expect(timing.durationMs).toBe(612);
    expect(timing.endOffsetMs).toBe(1485);
    expect(timing.startUtcClock).toBe("09:46:59.873");
    expect(timing.endUtcClock).toBe("09:47:00.485");

    const coverage = evaluateSpanLogCoverage(clientSpan, buildF03GapCoverage());
    expect(coverage.unavailable).toBe(true);
    expect(coverage.service).toBe("payment-svc");
    expect(coverage.interval?.startMs).toBe(T_0947);
    expect(coverage.interval?.endMs).toBe(T_0950);
  });

  it("rejects absent correlation IDs in exact mode instead of silently falling back to approximate search", () => {
    const built = buildRelatedLogRequest({
      traceId: "",
      span: F06_SPANS[1],
      mode: "exact_id",
    });
    expect(built.ok).toBe(false);
    if (!built.ok) {
      expect(built.status).toBe("absent_correlation_ids");
    }
  });
});

describe("TraceLogWorkbench component (#217 / F06)", () => {
  it("never fetches on hover or selection, agrees on span timing, and reports unavailable coverage (never 'no errors') inside the heartbeat gap", async () => {
    const fetcher = vi.fn<RelatedLogFetcher>(async () => ({
      records: {
        columns: [
          { key: "timestamp", type: "timestamp" },
          { key: "level", type: "string" },
          { key: "service", type: "string" },
          { key: "message", type: "string" },
          { key: "trace_id", type: "string" },
          { key: "span_id", type: "string" },
          { key: "correlation_mode", type: "string" },
        ],
        rows: [],
      },
    }));

    render(
      <TraceLogWorkbench
        traceId={TRACE_ID}
        spans={F06_SPANS}
        scope={{ service: "checkout-api", environment: "production", region: "eu-west-1", route: "/checkout" }}
        coverageMatrix={buildF03GapCoverage()}
        relatedLogFetcher={fetcher}
        initialSpanId={CLIENT_SPAN_ID}
      />,
    );

    // Inspector agrees with F06 fixture values and external instrumentation caveat.
    const inspector = screen.getByRole("region", { name: "Selected span inspector" });
    expect(within(inspector).getByText("+873 ms")).toBeTruthy();
    expect(within(inspector).getByText("612 ms")).toBeTruthy();
    expect(within(inspector).getByText("09:47:00.485 UTC")).toBeTruthy();
    expect(within(inspector).getByText("bank-gateway")).toBeTruthy();
    expect(within(inspector).getByText(/not established by a client span/i)).toBeTruthy();

    // Hovering and switching spans NEVER triggers a provider fetch.
    fireEvent.pointerEnter(screen.getByRole("button", { name: "checkout-api" }));
    fireEvent.click(screen.getByRole("button", { name: "checkout-api" }));
    fireEvent.click(screen.getByRole("button", { name: "payment-svc" }));
    expect(fetcher).not.toHaveBeenCalled();

    // Explicit Run related-log query returns 0 rows during the heartbeat gap -> shows Unavailable coverage, NEVER "No errors" or "No matching logs".
    fireEvent.click(screen.getByRole("button", { name: "Run related-log query" }));
    expect(fetcher).toHaveBeenCalledTimes(1);

    const logsRegion = screen.getByRole("region", { name: "Related logs" });
    await waitFor(() => {
      expect(logsRegion.querySelector('[data-log-status="unavailable_coverage"]')).toBeTruthy();
    });
    expect(logsRegion).toHaveTextContent(/Unavailable coverage/i);
    expect(logsRegion).toHaveTextContent(/\[09:47, 09:50\) UTC/);
    expect(logsRegion).not.toHaveTextContent(/No matching logs/i);
  });

  it("distinguishes verified exact ID matches from approximate search, flags partial results & auth denial, and cancels superseded queries", async () => {
    const signals: AbortSignal[] = [];
    let resolveFirst: ((res: QueryResult) => void) | undefined;

    const fetcher = vi.fn<RelatedLogFetcher>((req, signal) => {
      signals.push(signal);
      if (signals.length === 1) {
        return new Promise<QueryResult>((resolve) => {
          resolveFirst = resolve;
        });
      }
      if (req.mode === "approximate_service_time") {
        return Promise.resolve({
          truncated: true,
          records: {
            columns: [
              { key: "timestamp", type: "timestamp" },
              { key: "level", type: "string" },
              { key: "service", type: "string" },
              { key: "message", type: "string" },
              { key: "trace_id", type: "string" },
              { key: "span_id", type: "string" },
              { key: "correlation_mode", type: "string" },
            ],
            rows: [
              [new Date(T_TRACE_START + 900).toISOString(), "warn", "checkout-api", "slow checkout pipeline", "", "", "approximate_service_time"],
            ],
            truncated: true,
          },
        });
      }
      return Promise.reject(Object.assign(new Error("403 Forbidden"), { status: 403 }));
    });

    render(
      <TraceLogWorkbench
        traceId={TRACE_ID}
        spans={F06_SPANS}
        relatedLogFetcher={fetcher}
        initialSpanId={ROOT_SPAN_ID}
      />,
    );

    // Start first query in exact_id mode (stays pending).
    fireEvent.click(screen.getByRole("button", { name: "Run related-log query" }));
    expect(signals).toHaveLength(1);
    expect(signals[0].aborted).toBe(false);

    // Switch mode to approximate_service_time -> immediately cancels superseded in-flight request!
    fireEvent.click(screen.getByLabelText(/By approximate service\/time/i));
    expect(signals[0].aborted).toBe(true);

    // Resolving the aborted first request must NOT overwrite state.
    await act(async () => {
      resolveFirst?.({
        records: {
          columns: [{ key: "message", type: "string" }],
          rows: [["stale superseded log"]],
        },
      });
    });
    expect(screen.queryByText("stale superseded log")).toBeNull();

    // Run approximate query -> renders distinct approximate badge + partial result notice.
    fireEvent.click(screen.getByRole("button", { name: "Run related-log query" }));
    const logsRegion = screen.getByRole("region", { name: "Related logs" });
    await waitFor(() => {
      expect(within(logsRegion).getByText("slow checkout pipeline")).toBeTruthy();
    });
    expect(within(logsRegion).getByText("Approximate service + time search")).toBeTruthy();
    expect(logsRegion.querySelector('[data-log-partial="true"]')).toBeTruthy();

    // Switch back to exact_id mode and trigger 403 -> shows Authorization denied distinctly.
    fireEvent.click(screen.getByLabelText(/By exact identifier/i));
    fireEvent.click(screen.getByRole("button", { name: "Run related-log query" }));
    await waitFor(() => {
      expect(logsRegion.querySelector('[data-log-status="unauthorized"]')).toBeTruthy();
    });
    expect(within(logsRegion).getByText("Authorization denied")).toBeTruthy();
  });
});
