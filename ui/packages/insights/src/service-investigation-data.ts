/**
 * Pure data model and deterministic Study 05/06/08 fixture for #260
 * (Service investigation composition around primary evidence).
 *
 * Enforces strict separation between:
 * - Latest values (with explicit latestTimestampMs) vs Selected values (with selectedTimestampMs)
 * - Metric sample coverage (e.g. 28/31 with explicit missing intervals) vs
 *   Trace result coverage (e.g. "Partial result · 3 returned · total unknown")
 * - Authoritative shared [rangeStartMs, rangeEndMs] across primary latency + supporting tracks
 * - Broken line segments across missing buckets (zero interpolated strokes over gaps)
 */

export type ServiceInvestigationStatus = "ready" | "partial" | "empty" | "error";

export interface ServiceAnnotation {
  id: string;
  timestampMs: number;
  label: string;
  detail?: string;
}

export interface ServiceTimeSample {
  timestampMs: number;
  /** null denotes a missing expected sample — never coerced to 0. */
  p50Ms: number | null;
  p95Ms: number | null;
  p99Ms: number | null;
  requestsPerSec: number | null;
  errorRatioPct: number | null;
}

export type TraceSpanCoverageState = "complete" | "partial";

export interface ServiceInvestigationTrace {
  traceId: string;
  startTimestampMs: number;
  operation: string;
  durationMs: number;
  spanCoverage: TraceSpanCoverageState;
}

export interface TraceResultCoverage {
  status: "partial" | "complete" | "empty" | "error";
  returnedCount: number;
  /** When false, total matching traces in the store is unknown — never imply full coverage. */
  totalKnown: boolean;
  totalCount?: number;
  errorMessage?: string;
}

export interface ServiceInvestigationInput {
  title?: string;
  service: string;
  environment: string;
  rangeStartMs: number;
  rangeEndMs: number;
  stepMs: number;
  timeZone?: string;
  /** Optional explicit latest timestamp (defaults to last observed sample in range). */
  latestTimestampMs?: number;
  /** Optional initial selected timestamp (must remain independent from latest). */
  initialSelectedTimestampMs?: number | null;
  samples: readonly ServiceTimeSample[];
  annotations?: readonly ServiceAnnotation[];
  traces: readonly ServiceInvestigationTrace[];
  traceCoverage: TraceResultCoverage;
  status?: ServiceInvestigationStatus;
  errorMessage?: string;
}

export interface MissingInterval {
  startMs: number;
  endMs: number;
  missingTimestamps: number[];
}

export interface MetricCoverageSummary {
  expectedCount: number;
  observedCount: number;
  missingCount: number;
  missingIntervals: MissingInterval[];
  label: string;
}

export interface InvestigationReading {
  timestampMs: number;
  available: boolean;
  p50Ms: number | null;
  p95Ms: number | null;
  p99Ms: number | null;
  requestsPerSec: number | null;
  errorRatioPct: number | null;
}

export interface PlotSegmentPoint {
  timestampMs: number;
  value: number;
}

export interface ServiceInvestigationModel {
  title: string;
  service: string;
  environment: string;
  timeZone: string;
  rangeStartMs: number;
  rangeEndMs: number;
  stepMs: number;
  status: ServiceInvestigationStatus;
  errorMessage: string | null;
  /** Expected minute grid in authoritative [rangeStartMs, rangeEndMs], ordered chronologically. */
  grid: InvestigationReading[];
  metricCoverage: MetricCoverageSummary;
  traceCoverage: TraceResultCoverage;
  traceCoverageLabel: string;
  latest: InvestigationReading | null;
  annotations: ServiceAnnotation[];
  traces: ServiceInvestigationTrace[];
  /** Contiguous observed segments for each series — never bridges missing buckets. */
  segments: {
    p50: PlotSegmentPoint[][];
    p95: PlotSegmentPoint[][];
    p99: PlotSegmentPoint[][];
    requests: PlotSegmentPoint[][];
    errorRatio: PlotSegmentPoint[][];
  };
  domains: {
    latencyMaxMs: number;
    requestsMax: number;
    errorRatioMaxPct: number;
  };
}

export const SERVICE_INVESTIGATION_MOBILE_ORDER = [
  "scope-bar",
  "latest-strip",
  "latency-primary",
  "selected-inspector",
  "supporting-tracks",
  "matching-traces",
] as const;

export type ServiceInvestigationRegionId = (typeof SERVICE_INVESTIGATION_MOBILE_ORDER)[number];

/** Canonical UTC HH:MM formatting for axis ticks and timestamps. */
export function formatInvestigationTime(timestampMs: number, timeZone = "UTC", withSeconds = false): string {
  const formatter = new Intl.DateTimeFormat("en", {
    hour: "2-digit",
    minute: "2-digit",
    ...(withSeconds ? { second: "2-digit" } : {}),
    hour12: false,
    timeZone,
  });
  return formatter.format(new Date(timestampMs));
}

export function formatInvestigationTimeLabel(timestampMs: number, timeZone = "UTC"): string {
  const tzLabel = timeZone === "UTC" ? "UTC" : timeZone;
  return `${formatInvestigationTime(timestampMs, timeZone)} ${tzLabel}`;
}

export function formatLatencyMs(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "—";
  return `${Math.round(value)} ms`;
}

export function formatThroughputCompact(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "—";
  if (value >= 1000) {
    return `${(value / 1000).toFixed(2)}k req/s`;
  }
  return `${Math.round(value).toLocaleString("en-US")} req/s`;
}

export function formatThroughputExact(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "—";
  return `${Math.round(value).toLocaleString("en-US")} req/s`;
}

export function formatErrorRatioPct(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return "—";
  return `${value.toFixed(2)}%`;
}

export function formatTraceCoverageLabel(coverage: TraceResultCoverage): string {
  if (coverage.status === "error") {
    return coverage.errorMessage ? `Trace query failed · ${coverage.errorMessage}` : "Trace query failed";
  }
  if (coverage.status === "empty" && coverage.returnedCount === 0) {
    return coverage.totalKnown ? "0 returned · 0 matching" : "0 returned · total unknown";
  }
  if (coverage.status === "partial" || !coverage.totalKnown) {
    const totalSuffix =
      coverage.totalKnown && typeof coverage.totalCount === "number"
        ? `of ${coverage.totalCount} total`
        : "total unknown";
    return `Partial result · ${coverage.returnedCount} returned · ${totalSuffix}`;
  }
  const total = coverage.totalCount ?? coverage.returnedCount;
  return `${coverage.returnedCount} returned · ${total} total`;
}

function buildSegments(
  grid: readonly InvestigationReading[],
  pick: (row: InvestigationReading) => number | null,
): PlotSegmentPoint[][] {
  const segments: PlotSegmentPoint[][] = [];
  let current: PlotSegmentPoint[] = [];
  for (const row of grid) {
    const val = pick(row);
    if (row.available && val !== null && Number.isFinite(val)) {
      current.push({ timestampMs: row.timestampMs, value: val });
    } else if (current.length > 0) {
      segments.push(current);
      current = [];
    }
  }
  if (current.length > 0) segments.push(current);
  return segments;
}

function niceCeil(rawMax: number, step: number, fallback: number): number {
  if (!Number.isFinite(rawMax) || rawMax <= 0) return fallback;
  return Math.max(fallback, Math.ceil(rawMax / step) * step);
}

/**
 * Normalizes a service investigation payload into an authoritative shared-time grid,
 * keeping metric sample coverage strictly separate from trace result coverage.
 */
export function buildServiceInvestigationModel(input: ServiceInvestigationInput): ServiceInvestigationModel {
  const timeZone = input.timeZone ?? "UTC";
  const stepMs = Math.max(1_000, input.stepMs);
  const startMs = Math.min(input.rangeStartMs, input.rangeEndMs);
  const endMs = Math.max(input.rangeStartMs, input.rangeEndMs);

  const byTimestamp = new Map<number, ServiceTimeSample>();
  for (const sample of input.samples) {
    byTimestamp.set(sample.timestampMs, sample);
  }

  const grid: InvestigationReading[] = [];
  const expectedCount = Math.floor((endMs - startMs) / stepMs) + 1;
  for (let i = 0; i < expectedCount; i += 1) {
    const ts = startMs + i * stepMs;
    const raw = byTimestamp.get(ts);
    const hasObserved =
      raw !== undefined &&
      (raw.p50Ms !== null ||
        raw.p95Ms !== null ||
        raw.p99Ms !== null ||
        raw.requestsPerSec !== null ||
        raw.errorRatioPct !== null);
    grid.push({
      timestampMs: ts,
      available: hasObserved,
      p50Ms: raw?.p50Ms ?? null,
      p95Ms: raw?.p95Ms ?? null,
      p99Ms: raw?.p99Ms ?? null,
      requestsPerSec: raw?.requestsPerSec ?? null,
      errorRatioPct: raw?.errorRatioPct ?? null,
    });
  }

  const missingIntervals: MissingInterval[] = [];
  let observedCount = 0;
  let openMissing: MissingInterval | null = null;
  for (const row of grid) {
    if (row.available) {
      observedCount += 1;
      if (openMissing) {
        missingIntervals.push(openMissing);
        openMissing = null;
      }
    } else if (!openMissing) {
      openMissing = {
        startMs: row.timestampMs,
        endMs: row.timestampMs,
        missingTimestamps: [row.timestampMs],
      };
    } else {
      openMissing.endMs = row.timestampMs;
      openMissing.missingTimestamps.push(row.timestampMs);
    }
  }
  if (openMissing) missingIntervals.push(openMissing);

  const missingCount = Math.max(0, grid.length - observedCount);
  const metricCoverage: MetricCoverageSummary = {
    expectedCount: grid.length,
    observedCount,
    missingCount,
    missingIntervals,
    label: `Metric samples ${observedCount}/${grid.length}`,
  };

  let latest: InvestigationReading | null = null;
  if (typeof input.latestTimestampMs === "number") {
    latest = grid.find((row) => row.timestampMs === input.latestTimestampMs) ?? null;
  }
  if (!latest) {
    for (let i = grid.length - 1; i >= 0; i -= 1) {
      if (grid[i]!.available) {
        latest = grid[i]!;
        break;
      }
    }
  }

  const segments = {
    p50: buildSegments(grid, (row) => row.p50Ms),
    p95: buildSegments(grid, (row) => row.p95Ms),
    p99: buildSegments(grid, (row) => row.p99Ms),
    requests: buildSegments(grid, (row) => row.requestsPerSec),
    errorRatio: buildSegments(grid, (row) => row.errorRatioPct),
  };

  let maxLat = 0;
  let maxReq = 0;
  let maxErr = 0;
  for (const row of grid) {
    if (row.p99Ms !== null && row.p99Ms > maxLat) maxLat = row.p99Ms;
    if (row.p95Ms !== null && row.p95Ms > maxLat) maxLat = row.p95Ms;
    if (row.requestsPerSec !== null && row.requestsPerSec > maxReq) maxReq = row.requestsPerSec;
    if (row.errorRatioPct !== null && row.errorRatioPct > maxErr) maxErr = row.errorRatioPct;
  }

  let status: ServiceInvestigationStatus = input.status ?? "ready";
  if (status === "ready") {
    if (observedCount === 0 && input.traces.length === 0) {
      status = "empty";
    } else if (missingCount > 0 || input.traceCoverage.status === "partial") {
      status = "partial";
    }
  }

  return {
    title: input.title ?? "Service investigation",
    service: input.service,
    environment: input.environment,
    timeZone,
    rangeStartMs: startMs,
    rangeEndMs: endMs,
    stepMs,
    status,
    errorMessage: input.errorMessage ?? null,
    grid,
    metricCoverage,
    traceCoverage: input.traceCoverage,
    traceCoverageLabel: formatTraceCoverageLabel(input.traceCoverage),
    latest,
    annotations: [...(input.annotations ?? [])].filter(
      (ann) => ann.timestampMs >= startMs && ann.timestampMs <= endMs,
    ),
    traces: [...input.traces],
    segments,
    domains: {
      latencyMaxMs: niceCeil(maxLat, 100, 600),
      requestsMax: niceCeil(maxReq, 400, 1600),
      errorRatioMaxPct: niceCeil(maxErr, 0.25, 1.0),
    },
  };
}

/**
 * Canonical deterministic Study 05 / Study 06 / Study 08 fixture.
 * Identical data is rendered across Light and Dark theme comparisons:
 * - Scope: checkout-api · Production · 10:00–10:30 UTC (31 expected 1-minute samples)
 * - Missing expected samples: 10:22, 10:23, 10:24 UTC (3 missing, 28 observed)
 * - Latest (10:30 UTC): p95 197 ms, Requests 1.20k req/s (1,200), 5xx 0.18%
 * - Selected (10:18 UTC): p50 126 ms, p95 284 ms, p99 511 ms, Requests 1,240 req/s, 5xx 0.42%
 * - Annotation: Release v2.8.1 at 10:12 UTC
 * - Traces: Partial result · 3 returned · total unknown
 */
export function createStudy05ServiceInvestigationFixture(): ServiceInvestigationInput {
  const baseMs = Date.UTC(2026, 10, 11, 10, 0, 0);
  const minuteMs = 60_000;
  const missingMinutes = new Set([22, 23, 24]);

  // Deterministic per-minute profile anchored on Study 05 / 06 / 08 exact readings.
  const minuteData: Record<
    number,
    { p50: number; p95: number; p99: number; req: number; err: number }
  > = {
    0: { p50: 96, p95: 194, p99: 306, req: 1120, err: 0.17 },
    1: { p50: 98, p95: 190, p99: 318, req: 1180, err: 0.16 },
    2: { p50: 97, p95: 198, p99: 312, req: 1190, err: 0.18 },
    3: { p50: 95, p95: 192, p99: 309, req: 1210, err: 0.17 },
    4: { p50: 99, p95: 196, p99: 320, req: 1200, err: 0.18 },
    5: { p50: 100, p95: 199, p99: 314, req: 1185, err: 0.17 },
    6: { p50: 97, p95: 191, p99: 311, req: 1220, err: 0.19 },
    7: { p50: 98, p95: 198, p99: 321, req: 1195, err: 0.18 },
    8: { p50: 96, p95: 195, p99: 315, req: 1205, err: 0.17 },
    9: { p50: 101, p95: 202, p99: 325, req: 1170, err: 0.18 },
    10: { p50: 103, p95: 208, p99: 322, req: 1150, err: 0.19 },
    11: { p50: 100, p95: 204, p99: 316, req: 1190, err: 0.17 },
    12: { p50: 102, p95: 206, p99: 314, req: 1210, err: 0.18 }, // Release v2.8.1
    13: { p50: 104, p95: 210, p99: 320, req: 1190, err: 0.2 },
    14: { p50: 108, p95: 214, p99: 326, req: 1205, err: 0.21 },
    15: { p50: 110, p95: 224, p99: 332, req: 1195, err: 0.24 },
    16: { p50: 114, p95: 232, p99: 348, req: 1215, err: 0.27 },
    17: { p50: 118, p95: 221, p99: 365, req: 1225, err: 0.34 },
    18: { p50: 126, p95: 284, p99: 511, req: 1240, err: 0.42 }, // Selected peak
    19: { p50: 115, p95: 234, p99: 382, req: 1230, err: 0.31 },
    20: { p50: 109, p95: 218, p99: 346, req: 1210, err: 0.25 },
    21: { p50: 104, p95: 204, p99: 328, req: 1200, err: 0.2 },
    // 22, 23, 24 are missing expected minute samples
    25: { p50: 102, p95: 206, p99: 334, req: 1205, err: 0.19 },
    26: { p50: 100, p95: 202, p99: 329, req: 1195, err: 0.18 },
    27: { p50: 99, p95: 200, p99: 335, req: 1210, err: 0.19 },
    28: { p50: 101, p95: 199, p99: 332, req: 1205, err: 0.18 },
    29: { p50: 99, p95: 198, p99: 338, req: 1200, err: 0.18 },
    30: { p50: 98, p95: 197, p99: 340, req: 1200, err: 0.18 }, // Latest
  };

  const samples: ServiceTimeSample[] = [];
  for (let m = 0; m <= 30; m += 1) {
    if (missingMinutes.has(m)) continue;
    const entry = minuteData[m]!;
    samples.push({
      timestampMs: baseMs + m * minuteMs,
      p50Ms: entry.p50,
      p95Ms: entry.p95,
      p99Ms: entry.p99,
      requestsPerSec: entry.req,
      errorRatioPct: entry.err,
    });
  }

  return {
    title: "Service investigation",
    service: "checkout-api",
    environment: "Production",
    rangeStartMs: baseMs,
    rangeEndMs: baseMs + 30 * minuteMs,
    stepMs: minuteMs,
    timeZone: "UTC",
    latestTimestampMs: baseMs + 30 * minuteMs,
    initialSelectedTimestampMs: baseMs + 18 * minuteMs,
    samples,
    annotations: [
      {
        id: "release-v2.8.1",
        timestampMs: baseMs + 12 * minuteMs,
        label: "Release v2.8.1",
        detail: "Canary rollout reached 100% traffic",
      },
    ],
    traces: [
      {
        traceId: "7f9a2e6d6b0a",
        startTimestampMs: baseMs + 18 * minuteMs,
        operation: "POST /checkouts",
        durationMs: 511,
        spanCoverage: "complete",
      },
      {
        traceId: "2b3c8d1f9e77",
        startTimestampMs: baseMs + 18 * minuteMs + 1_000,
        operation: "POST /checkouts",
        durationMs: 286,
        spanCoverage: "partial",
      },
      {
        traceId: "a9e0c4b3d118",
        startTimestampMs: baseMs + 18 * minuteMs + 2_000,
        operation: "POST /payments/authorize",
        durationMs: 124,
        spanCoverage: "partial",
      },
    ],
    traceCoverage: {
      status: "partial",
      returnedCount: 3,
      totalKnown: false,
    },
  };
}
