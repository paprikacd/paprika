import { z } from "zod";
import { NO_DATA } from "./benign-states";

/**
 * Shared evidence coverage & provenance contract (F03 / #216).
 * Separates expected-observation policies from sampling configuration, source instrumentation,
 * query failures, zero-valued observations, and ordinary quiet windows.
 */

export const EVIDENCE_COVERAGE_STATES = [
  "received",
  "zero_valued",
  "no_data",
  "missing_expected",
  "sampled",
  "stale",
  "failed",
  "partial",
  "uninstrumented",
] as const;

export type EvidenceCoverageState = (typeof EVIDENCE_COVERAGE_STATES)[number];

export const EXPECTED_OBSERVATION_KINDS = [
  "none",
  "expected_bins",
  "expected_heartbeat",
  "event_driven",
] as const;

export type ExpectedObservationKind = (typeof EXPECTED_OBSERVATION_KINDS)[number];

export const expectedObservationPolicySchema = z.object({
  kind: z.enum(EXPECTED_OBSERVATION_KINDS),
  binSeconds: z.number().int().positive().optional(),
  expectedBins: z.number().int().nonnegative().optional(),
  receivedBins: z.number().int().nonnegative().optional(),
});

export type ExpectedObservationPolicy = z.infer<typeof expectedObservationPolicySchema>;

export const samplingPolicySchema = z.object({
  configuredPercent: z.number().min(0).max(100).optional(),
  basis: z.string().optional(),
  /** Always kept separate from configuredPercent; configured sampling never implies measured coverage. */
  collectionCoverage: z.enum(["unknown", "measured"]),
});

export type SamplingPolicy = z.infer<typeof samplingPolicySchema>;

export const evidenceProvenanceSchema = z.object({
  providerId: z.string().optional(),
  sourceName: z.string().optional(),
  query: z.string().optional(),
  service: z.string().optional(),
  environment: z.string().optional(),
  region: z.string().optional(),
  route: z.string().optional(),
  windowStartMs: z.number().optional(),
  windowEndMs: z.number().optional(),
  instrumentation: z.enum(["instrumented", "uninstrumented", "unknown"]).optional(),
});

export type EvidenceProvenance = z.infer<typeof evidenceProvenanceSchema>;

export const evidenceCoverageIntervalSchema = z.object({
  startMs: z.number(),
  endMs: z.number(),
  state: z.enum(EVIDENCE_COVERAGE_STATES),
  detail: z.string().optional(),
});

export type EvidenceCoverageInterval = z.infer<typeof evidenceCoverageIntervalSchema>;

export const evidenceCoverageSchema = z.object({
  state: z.enum(EVIDENCE_COVERAGE_STATES),
  expectation: expectedObservationPolicySchema.optional(),
  sampling: samplingPolicySchema.optional(),
  provenance: evidenceProvenanceSchema.optional(),
  gaps: z.array(evidenceCoverageIntervalSchema).optional(),
  failureCode: z.string().optional(),
});

export type EvidenceCoverage = z.infer<typeof evidenceCoverageSchema>;

export const COVERAGE_STATE_META: Record<
  EvidenceCoverageState,
  { label: string; shortLabel: string; glyph: string }
> = {
  received: { label: "Received", shortLabel: "Received", glyph: "✓" },
  zero_valued: { label: "Observed zero", shortLabel: "Zero", glyph: "0" },
  no_data: { label: "No observations (quiet)", shortLabel: NO_DATA, glyph: "·" },
  missing_expected: { label: "Expected (missing)", shortLabel: "Missing", glyph: "✕" },
  sampled: { label: "Sampling policy · coverage unknown", shortLabel: "Sampled", glyph: "○" },
  stale: { label: "Stale", shortLabel: "Stale", glyph: "◷" },
  failed: { label: "Query failed", shortLabel: "Failed", glyph: "!" },
  partial: { label: "Partial / truncated", shortLabel: "Partial", glyph: "◐" },
  uninstrumented: { label: "Uninstrumented", shortLabel: "Uninst.", glyph: "—" },
};

export interface EvidenceScope {
  service: string;
  environment?: string;
  region?: string;
  route?: string;
}

export interface EvidenceBinInput {
  startMs: number;
  endMs: number;
  observedCount?: number;
  observedZero?: boolean;
  queryFailed?: boolean;
  failureCode?: string;
  truncated?: boolean;
  stale?: boolean;
  detail?: string;
}

export interface EvidenceTrackInput {
  id: string;
  service: string;
  signal: string;
  providerId?: string;
  sourceName?: string;
  query?: string;
  instrumentation?: "instrumented" | "uninstrumented" | "unknown";
  expectation: ExpectedObservationPolicy;
  sampling?: SamplingPolicy;
  /** Optional sparse bin inputs keyed by bin startMs; bins absent from this list are evaluated against expectation/instrumentation/sampling. */
  bins?: readonly EvidenceBinInput[];
  /** Explicit observed intervals [startMs, endMs) treated as received unless overridden in `bins`. */
  receivedIntervals?: readonly { startMs: number; endMs: number }[];
  /** Explicit missing intervals [startMs, endMs) treated as absent (evaluated against expectation). */
  absentIntervals?: readonly { startMs: number; endMs: number }[];
  queryFailed?: boolean;
  failureCode?: string;
}

export interface EvidenceCoverageCell {
  trackId: string;
  binIndex: number;
  startMs: number;
  endMs: number;
  state: EvidenceCoverageState;
  label: string;
  glyph: string;
  observedCount: number;
  detail?: string;
  failureCode?: string;
}

export interface EvidenceCoverageTrack {
  id: string;
  service: string;
  signal: string;
  providerId?: string;
  sourceName?: string;
  query?: string;
  instrumentation: "instrumented" | "uninstrumented" | "unknown";
  expectation: ExpectedObservationPolicy;
  sampling?: SamplingPolicy;
  cells: EvidenceCoverageCell[];
  expectedBins: number;
  receivedBins: number;
  missingExpectedIntervals: EvidenceCoverageInterval[];
}

export interface EvidenceConclusionItem {
  id: string;
  kind: "observed" | "candidate_explanation" | "missing_evidence";
  text: string;
  trackId?: string;
  highlightStartMs?: number;
  highlightEndMs?: number;
}

export interface EvidenceCoverageMatrix {
  scope: EvidenceScope;
  scopeKey: string;
  windowStartMs: number;
  windowEndMs: number;
  binMs: number;
  bins: { index: number; startMs: number; endMs: number }[];
  tracks: EvidenceCoverageTrack[];
  conclusions: EvidenceConclusionItem[];
}

/**
 * Classifies one half-open [startMs, endMs) interval using strict policy separation:
 * - Failed query -> failed
 * - Uninstrumented source -> uninstrumented
 * - Sampling policy -> sampled (never equates configured % to measured coverage)
 * - Observed count > 0 -> partial (if truncated), zero_valued (if observed zero), else received
 * - Observed count === 0 -> stale (if stale), missing_expected (ONLY if periodic/heartbeat expected), else no_data
 */
export function classifyIntervalCoverage(input: {
  instrumentation?: "instrumented" | "uninstrumented" | "unknown";
  expectation: ExpectedObservationKind;
  sampling?: SamplingPolicy;
  queryFailed?: boolean;
  truncated?: boolean;
  stale?: boolean;
  observedCount?: number;
  observedZero?: boolean;
}): EvidenceCoverageState {
  if (input.queryFailed) return "failed";
  if (input.instrumentation === "uninstrumented") return "uninstrumented";
  if (input.sampling && input.sampling.configuredPercent !== undefined) {
    return "sampled";
  }
  const count = input.observedCount ?? 0;
  if (count > 0) {
    if (input.truncated) return "partial";
    if (input.observedZero) return "zero_valued";
    return "received";
  }
  if (input.stale) return "stale";
  if (input.expectation === "expected_bins" || input.expectation === "expected_heartbeat") {
    return "missing_expected";
  }
  return "no_data";
}

export function expectedBinCount(windowStartMs: number, windowEndMs: number, binMs: number): number {
  if (windowEndMs <= windowStartMs || binMs <= 0) return 0;
  return Math.ceil((windowEndMs - windowStartMs) / binMs);
}

/**
 * Formats sampling policy without ever collapsing configured sampling % into measured collection coverage.
 */
export function formatSamplingCoverageSummary(sampling: SamplingPolicy): {
  policyText: string;
  coverageText: string;
} {
  const policyText =
    sampling.configuredPercent !== undefined
      ? `${sampling.configuredPercent}%`
      : "Configured";
  const coverageText =
    sampling.collectionCoverage === "measured" ? "Measured" : "Unknown";
  return { policyText, coverageText };
}

export function scopeIdentityKey(scope: EvidenceScope, windowStartMs: number, windowEndMs: number): string {
  return [
    scope.service,
    scope.environment ?? "",
    scope.region ?? "",
    scope.route ?? "",
    String(windowStartMs),
    String(windowEndMs),
  ].join("|");
}

function overlapsHalfOpen(startA: number, endA: number, startB: number, endB: number): boolean {
  return startA < endB && startB < endA;
}

/**
 * Builds the canonical service × signal × time coverage matrix over [windowStartMs, windowEndMs).
 */
export function buildEvidenceCoverageMatrix(input: {
  scope: EvidenceScope;
  windowStartMs: number;
  windowEndMs: number;
  binMs: number;
  tracks: readonly EvidenceTrackInput[];
  conclusions?: readonly EvidenceConclusionItem[];
}): EvidenceCoverageMatrix {
  const count = expectedBinCount(input.windowStartMs, input.windowEndMs, input.binMs);
  const bins = Array.from({ length: count }, (_, index) => {
    const startMs = input.windowStartMs + index * input.binMs;
    const endMs = Math.min(input.windowEndMs, startMs + input.binMs);
    return { index, startMs, endMs };
  });

  const tracks: EvidenceCoverageTrack[] = input.tracks.map((track) => {
    const instrumentation = track.instrumentation ?? "instrumented";
    const explicitByStart = new Map<number, EvidenceBinInput>();
    for (const b of track.bins ?? []) {
      explicitByStart.set(b.startMs, b);
    }

    const cells: EvidenceCoverageCell[] = bins.map((bin) => {
      const explicit = explicitByStart.get(bin.startMs);
      let observedCount = explicit?.observedCount;
      if (observedCount === undefined) {
        const inAbsent = (track.absentIntervals ?? []).some((iv) =>
          overlapsHalfOpen(bin.startMs, bin.endMs, iv.startMs, iv.endMs),
        );
        const inReceived = (track.receivedIntervals ?? []).some((iv) =>
          overlapsHalfOpen(bin.startMs, bin.endMs, iv.startMs, iv.endMs),
        );
        observedCount = inAbsent ? 0 : inReceived ? 1 : 0;
      }

      const state = classifyIntervalCoverage({
        instrumentation,
        expectation: track.expectation.kind,
        sampling: track.sampling,
        queryFailed: explicit?.queryFailed ?? track.queryFailed,
        truncated: explicit?.truncated,
        stale: explicit?.stale,
        observedCount,
        observedZero: explicit?.observedZero,
      });

      const meta = COVERAGE_STATE_META[state];
      return {
        trackId: track.id,
        binIndex: bin.index,
        startMs: bin.startMs,
        endMs: bin.endMs,
        state,
        label: meta.label,
        glyph: meta.glyph,
        observedCount,
        detail: explicit?.detail,
        failureCode: explicit?.failureCode ?? track.failureCode,
      };
    });

    // Coalesce contiguous missing_expected cells into exact half-open gap intervals [startMs, endMs).
    const missingExpectedIntervals: EvidenceCoverageInterval[] = [];
    for (const cell of cells) {
      if (cell.state !== "missing_expected") continue;
      const last = missingExpectedIntervals[missingExpectedIntervals.length - 1];
      if (last && last.endMs === cell.startMs) {
        last.endMs = cell.endMs;
      } else {
        missingExpectedIntervals.push({
          startMs: cell.startMs,
          endMs: cell.endMs,
          state: "missing_expected",
          detail: `Missing expected ${track.signal}`,
        });
      }
    }

    const expectedBins =
      track.expectation.kind === "expected_bins" || track.expectation.kind === "expected_heartbeat"
        ? (track.expectation.expectedBins ?? bins.length)
        : 0;
    const receivedBins = cells.filter((c) => c.state === "received" || c.state === "zero_valued" || c.state === "partial").length;

    return {
      id: track.id,
      service: track.service,
      signal: track.signal,
      providerId: track.providerId,
      sourceName: track.sourceName,
      query: track.query,
      instrumentation,
      expectation: {
        ...track.expectation,
        binSeconds: track.expectation.binSeconds ?? Math.round(input.binMs / 1000),
        expectedBins,
        receivedBins,
      },
      sampling: track.sampling
        ? {
            ...track.sampling,
            // Guardrail: never allow configured sampling to silently convert into measured coverage unless explicitly supplied as measured.
            collectionCoverage: track.sampling.collectionCoverage ?? "unknown",
          }
        : undefined,
      cells,
      expectedBins,
      receivedBins,
      missingExpectedIntervals,
    };
  });

  return {
    scope: input.scope,
    scopeKey: scopeIdentityKey(input.scope, input.windowStartMs, input.windowEndMs),
    windowStartMs: input.windowStartMs,
    windowEndMs: input.windowEndMs,
    binMs: input.binMs,
    bins,
    tracks,
    conclusions: [...(input.conclusions ?? [])],
  };
}

/**
 * Queries the coverage state for a given service + signal at an exact timestamp (used by #217 trace-log correlation
 * to distinguish unavailable coverage during a heartbeat gap from "no matching logs").
 */
export function coverageAtTimestamp(
  matrix: EvidenceCoverageMatrix,
  service: string,
  signal: string,
  timestampMs: number,
): {
  state: EvidenceCoverageState;
  interval?: EvidenceCoverageInterval;
  track?: EvidenceCoverageTrack;
} | null {
  const track = matrix.tracks.find((t) => t.service === service && t.signal === signal);
  if (!track) return null;
  const gap = track.missingExpectedIntervals.find(
    (iv) => timestampMs >= iv.startMs && timestampMs < iv.endMs,
  );
  if (gap) {
    return { state: "missing_expected", interval: gap, track };
  }
  const cell = track.cells.find((c) => timestampMs >= c.startMs && timestampMs < c.endMs);
  if (!cell) return null;
  return {
    state: cell.state,
    interval: { startMs: cell.startMs, endMs: cell.endMs, state: cell.state, detail: cell.detail },
    track,
  };
}
