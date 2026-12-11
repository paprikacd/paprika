import { coverageAtTimestamp, type EvidenceCoverageInterval, type EvidenceCoverageMatrix, type EvidenceScope } from "./evidence-coverage";
import type { QueryResult } from "./schema";
import type { Span } from "./trace-fetcher";

export type RelatedLogCorrelationMode = "exact_id" | "approximate_service_time";

export type RelatedLogStatus =
  | "not_queried"
  | "loading"
  | "matched"
  | "no_matches"
  | "absent_correlation_ids"
  | "unavailable_coverage"
  | "unauthorized"
  | "error";

export interface RelatedLogRequest {
  traceId?: string;
  spanId?: string;
  service: string;
  environment?: string;
  region?: string;
  route?: string;
  mode: RelatedLogCorrelationMode;
  startMs: number;
  endMs: number;
  limit: number;
}

export type RelatedLogFetcher = (
  request: RelatedLogRequest,
  signal: AbortSignal,
) => Promise<QueryResult>;

export interface CorrelatedLogRow {
  timestampMs: number;
  level: string;
  service: string;
  message: string;
  traceId: string;
  spanId: string;
  correlationMode: RelatedLogCorrelationMode;
}

export interface SpanTimingSummary {
  traceStartMs: number;
  startTimeMs: number;
  endTimeMs: number;
  startOffsetMs: number;
  durationMs: number;
  endOffsetMs: number;
  startUtcClock: string;
  endUtcClock: string;
}

export interface SpanCoverageCheck {
  unavailable: boolean;
  service?: string;
  signal?: string;
  interval?: EvidenceCoverageInterval;
}

const VALID_TRACE_HEX = /^[a-fA-F0-9]{32}$/;
const VALID_SPAN_HEX = /^[a-fA-F0-9]{16}$/;

/** Formats a Unix ms instant as HH:MM:SS.mmm UTC for exact span-timing arithmetic inspection. */
export function formatUtcMillis(ms: number): string {
  const d = new Date(ms);
  const hh = String(d.getUTCHours()).padStart(2, "0");
  const mm = String(d.getUTCMinutes()).padStart(2, "0");
  const ss = String(d.getUTCSeconds()).padStart(2, "0");
  const mmm = String(d.getUTCMilliseconds()).padStart(3, "0");
  return `${hh}:${mm}:${ss}.${mmm}`;
}

export function formatHalfOpenUtcHm(startMs: number, endMs: number): string {
  const fmt = (ms: number) => {
    const d = new Date(ms);
    return `${String(d.getUTCHours()).padStart(2, "0")}:${String(d.getUTCMinutes()).padStart(2, "0")}`;
  };
  return `[${fmt(startMs)}, ${fmt(endMs)})`;
}

/**
 * Computes arithmetically consistent offset, duration, and absolute UTC bounds for a span.
 * Example (F06): traceStart=09:46:59.000, span start=+873 ms, duration=612 ms => endOffset=+1485 ms, end=09:47:00.485 UTC.
 */
export function spanTimingSummary(span: Span, traceStartMs: number): SpanTimingSummary {
  const startTimeMs = span.startTime;
  const durationMs = Math.max(0, span.durationMs);
  const endTimeMs = startTimeMs + durationMs;
  const startOffsetMs = startTimeMs - traceStartMs;
  const endOffsetMs = startOffsetMs + durationMs;
  return {
    traceStartMs,
    startTimeMs,
    endTimeMs,
    startOffsetMs,
    durationMs,
    endOffsetMs,
    startUtcClock: formatUtcMillis(startTimeMs),
    endUtcClock: formatUtcMillis(endTimeMs),
  };
}

export function spanRemotePeer(span: Span): string | null {
  const peer = span.attributes?.find(
    (attr) => attr.key === "peer.service" || attr.key === "net.peer.name" || attr.key === "server.address",
  )?.value;
  return peer?.trim() ? peer.trim() : null;
}

export function externalInstrumentationNote(span: Span): string | null {
  const peer = spanRemotePeer(span);
  if (span.kind === "client" || peer) {
    return peer
      ? `External service instrumentation for ${peer} is not established by a client span.`
      : "External service instrumentation is not established by a client span.";
  }
  return null;
}

export function buildRelatedLogRequest(input: {
  traceId?: string;
  span: Span;
  mode: RelatedLogCorrelationMode;
  scope?: EvidenceScope;
  paddingMs?: number;
  limit?: number;
}): { ok: true; request: RelatedLogRequest } | { ok: false; status: "absent_correlation_ids"; message: string } {
  const cleanTraceId = input.traceId?.trim() ?? "";
  const cleanSpanId = input.span.spanId?.trim() ?? "";
  const paddingMs = Math.max(0, Math.min(60_000, input.paddingMs ?? 5_000));
  const limit = Math.max(1, Math.min(200, input.limit ?? 50));

  if (input.mode === "exact_id") {
    if (!VALID_TRACE_HEX.test(cleanTraceId)) {
      return {
        ok: false,
        status: "absent_correlation_ids",
        message: "Verified 32-character trace identifier is absent; switch to approximate service/time search if needed.",
      };
    }
    if (cleanSpanId && !VALID_SPAN_HEX.test(cleanSpanId)) {
      return {
        ok: false,
        status: "absent_correlation_ids",
        message: "Selected span identifier is not a valid 16-character span ID for exact correlation.",
      };
    }
  }

  const startMs = Math.floor(input.span.startTime - paddingMs);
  const endMs = Math.ceil(input.span.startTime + Math.max(1, input.span.durationMs) + paddingMs);

  return {
    ok: true,
    request: {
      traceId: cleanTraceId || undefined,
      spanId: cleanSpanId || undefined,
      service: input.span.service || input.scope?.service || "unknown",
      environment: input.scope?.environment,
      region: input.scope?.region,
      route: input.scope?.route,
      mode: input.mode,
      startMs,
      endMs,
      limit,
    },
  };
}

/**
 * Checks whether the selected span's start or end timestamp overlaps a missing_expected log gap
 * in the shared #216 coverage matrix (e.g. a timeout at 09:47:00.485 UTC inside [09:47, 09:50)).
 */
export function evaluateSpanLogCoverage(
  span: Span,
  coverageMatrix?: EvidenceCoverageMatrix,
  preferredService?: string,
  preferredSignal?: string,
): SpanCoverageCheck {
  if (!coverageMatrix) return { unavailable: false };
  const startMs = span.startTime;
  const endMs = span.startTime + Math.max(0, span.durationMs);

  // First check preferred service/signal if specified.
  if (preferredService && preferredSignal) {
    for (const ts of [startMs, endMs]) {
      const hit = coverageAtTimestamp(coverageMatrix, preferredService, preferredSignal, ts);
      if (hit?.state === "missing_expected" || hit?.state === "uninstrumented" || hit?.state === "failed") {
        return {
          unavailable: true,
          service: preferredService,
          signal: preferredSignal,
          interval: hit.interval,
        };
      }
    }
  }

  // Otherwise check any expected-heartbeat or log track overlapping the span interval.
  for (const track of coverageMatrix.tracks) {
    if (track.expectation.kind !== "expected_heartbeat" && !track.signal.includes("log")) continue;
    for (const gap of track.missingExpectedIntervals) {
      if (startMs < gap.endMs && endMs >= gap.startMs) {
        return {
          unavailable: true,
          service: track.service,
          signal: track.signal,
          interval: gap,
        };
      }
    }
  }
  return { unavailable: false };
}

/**
 * Projects canonical Insights QueryResult.records (typed RecordFrame) into typed CorrelatedLogRow entries.
 */
export function extractLogRowsFromQueryResult(
  result: QueryResult,
  requestedMode: RelatedLogCorrelationMode,
): CorrelatedLogRow[] {
  const frame = result.records;
  if (!frame || !frame.columns.length || !frame.rows.length) return [];

  const colIndex = new Map<string, number>();
  frame.columns.forEach((col, idx) => colIndex.set(col.key.toLowerCase(), idx));
  const at = (row: unknown[], ...names: string[]): unknown => {
    for (const name of names) {
      const idx = colIndex.get(name);
      if (idx !== undefined && idx < row.length) return row[idx];
    }
    return undefined;
  };

  return frame.rows.map((row) => {
    const rawTs = at(row, "timestamp", "time", "ts");
    const tsMs =
      typeof rawTs === "number"
        ? rawTs
        : typeof rawTs === "string"
          ? Date.parse(rawTs) || 0
          : 0;
    const rawMode = String(at(row, "correlation_mode", "correlationmode") ?? requestedMode);
    const correlationMode: RelatedLogCorrelationMode =
      rawMode === "exact_id" ? "exact_id" : "approximate_service_time";
    return {
      timestampMs: tsMs,
      level: String(at(row, "level", "severity") ?? "info"),
      service: String(at(row, "service") ?? ""),
      message: String(at(row, "message", "body", "line") ?? ""),
      traceId: String(at(row, "trace_id", "traceid") ?? ""),
      spanId: String(at(row, "span_id", "spanid") ?? ""),
      correlationMode,
    };
  });
}

export function classifyRelatedLogError(error: unknown): "aborted" | "unauthorized" | "error" {
  if (error instanceof DOMException && error.name === "AbortError") return "aborted";
  if (error instanceof Error && error.name === "AbortError") return "aborted";
  const status = (error as { status?: number } | null)?.status;
  if (status === 401 || status === 403) return "unauthorized";
  const msg = error instanceof Error ? error.message : String(error ?? "");
  if (/\b(401|403|unauthorized|forbidden|permission denied|not authorized)\b/i.test(msg)) {
    return "unauthorized";
  }
  return "error";
}
